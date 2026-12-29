// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"cmp"
	"net/netip"
	"slices"
)

// extent is what a rule matches, in a form that is quick to compare: with the largest file every rule is
// compared with every other one.
type extent struct {
	rule     Rule
	networks []netip.Prefix // sorted, none inside another
	hosts    map[string]bool
	ports    []PortRange // sorted, with a gap between any two
}

func newExtent(r Rule) extent {
	e := extent{rule: r, hosts: map[string]bool{}}
	var networks []netip.Prefix
	for _, t := range r.Remote {
		if host, ok := t.Host(); ok {
			e.hosts[host] = true
		} else {
			networks = append(networks, t.prefix)
		}
	}
	slices.SortFunc(networks, func(a, b netip.Prefix) int {
		return cmp.Or(a.Addr().Compare(b.Addr()), cmp.Compare(a.Bits(), b.Bits()))
	})
	// Two networks are either apart or one is inside the other, and the outer one comes first.
	for _, n := range networks {
		if last := len(e.networks) - 1; last < 0 || !contains(e.networks[last], n) {
			e.networks = append(e.networks, n)
		}
	}

	ports := slices.SortedFunc(slices.Values(r.Ports), func(a, b PortRange) int { return cmp.Compare(a.first, b.first) })
	for _, p := range ports {
		if last := len(e.ports) - 1; last >= 0 && int(p.first) <= int(e.ports[last].last)+1 {
			e.ports[last].last = max(e.ports[last].last, p.last)
		} else {
			e.ports = append(e.ports, p)
		}
	}
	return e
}

func contains(outer, inner netip.Prefix) bool {
	return outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr())
}

// covers reports whether everything that l matches is matched by e too. It says yes only when that is
// certain: a host name is covered by the same name alone, because its addresses are not known here, and
// every network and every range of ports has to fit into one of e.
func (e extent) covers(l extent) bool {
	a, b := e.rule, l.rule
	return a.Direction == b.Direction &&
		(a.Protocol == AnyProtocol || a.Protocol == b.Protocol) &&
		(a.Interface.IsAny() || a.Interface == b.Interface) &&
		(len(e.ports) == 0 || len(l.ports) > 0 && !slices.ContainsFunc(l.ports, func(p PortRange) bool { return !e.hasPorts(p) })) &&
		(len(a.Remote) == 0 || len(b.Remote) > 0 && !slices.ContainsFunc(b.Remote, func(t Target) bool { return !e.hasRemote(t) }))
}

func (e extent) hasPorts(p PortRange) bool {
	return slices.ContainsFunc(e.ports, func(own PortRange) bool { return own.first <= p.first && p.last <= own.last })
}

func (e extent) hasRemote(t Target) bool {
	if host, ok := t.Host(); ok {
		return e.hosts[host]
	}
	// Only the last network that does not begin behind the address can hold it.
	at, found := slices.BinarySearchFunc(e.networks, t.prefix.Addr(), func(own netip.Prefix, addr netip.Addr) int {
		return own.Addr().Compare(addr)
	})
	if !found {
		at--
	}
	return at >= 0 && contains(e.networks[at], t.prefix)
}

// cover says that a rule comes too late, because the rule at the place by has the same traffic before it.
type cover struct {
	by   int
	risk Risk
}

// coverOf looks for one earlier rule that covers the last one of list, both enabled. pf renders pass rules
// with flags S/SA: of TCP they take only the packet that opens a connection. So behind a pass rule a
// block rule still gets the TCP packets that belong to no connection pf knows. Everything else that is
// covered never applies.
func coverOf(list []extent) (cover, bool) {
	l := list[len(list)-1]
	late := cover{by: -1}
	for i, e := range list[:len(list)-1] {
		if e.rule.State != Enabled || !e.covers(l) {
			continue
		}
		tcp := l.rule.Protocol == AnyProtocol || l.rule.Protocol == TCP
		if e.rule.Action == Pass && l.rule.Action == Block && tcp {
			if late.by < 0 {
				late = cover{i, RiskTooLate}
			}
			continue
		}
		return cover{i, RiskNeverApplies}, true
	}
	return late, late.by >= 0
}
