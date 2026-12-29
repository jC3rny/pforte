// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package render turns validated rules and resolved addresses into pf text. It is pure: it looks up
// no names and reads no files. Every character it writes comes from a checked type or from a literal
// in this file.
package render

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/jC3rny/pforte/internal/rules"
)

// Addresses holds the resolved addresses of every host in rules.Set.Hosts.
type Addresses map[string][]netip.Addr

const header = "# Rendered by pforte, changes made here are lost.\n"

// Ruleset renders the enabled rules in their order, first the tables, then the rules. It validates
// the set again, so that nothing unchecked can reach pf, and reports all hosts without an address.
// Without an enabled rule the result is an empty but valid ruleset. This is the text for pf: names and
// notes are not in it.
func Ruleset(set rules.Set, resolved Addresses) ([]byte, error) {
	return ruleset(set, resolved, func(*bytes.Buffer, int, rules.Rule) {})
}

// Annotated is Ruleset for people: a comment above a rule with a name says it. It must not go to pf.
func Annotated(set rules.Set, resolved Addresses) ([]byte, error) {
	return ruleset(set, resolved, func(out *bytes.Buffer, at int, r rules.Rule) {
		if r.Name != (rules.Name{}) {
			fmt.Fprintf(out, "# rule %d %q\n", at+1, r.Name)
		}
	})
}

func ruleset(set rules.Set, resolved Addresses, comment func(*bytes.Buffer, int, rules.Rule)) ([]byte, error) {
	if err := rules.Validate(set); err != nil {
		return nil, err
	}
	var tables, lines bytes.Buffer
	var errs []error
	for i, r := range set.Rules {
		if r.State != rules.Enabled {
			continue
		}
		if len(r.Remote) > 0 {
			entries, err := TableEntries(r, resolved)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			fmt.Fprintf(&tables, "table <%s> { %s }\n", TableName(r.ID), strings.Join(entries, " "))
		}
		comment(&lines, i, r)
		writeRule(&lines, r)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return slices.Concat([]byte(header), tables.Bytes(), lines.Bytes()), nil
}

// TableName returns the name of the pf table that holds the remote list of a rule.
func TableName(id rules.ID) string { return "r_" + id.String() }

// TableEntries returns the content of the table of a rule as pf reads it: networks and addresses,
// sorted, each once. It is nil for a rule for any remote, which has no table.
func TableEntries(r rules.Rule, resolved Addresses) ([]string, error) {
	var prefixes []netip.Prefix
	var errs []error
	for _, target := range r.Remote {
		if prefix, ok := target.Prefix(); ok {
			prefixes = append(prefixes, prefix)
			continue
		}
		host, _ := target.Host()
		if len(resolved[host]) == 0 {
			errs = append(errs, fmt.Errorf("rule %s: no address known for host %s", r.Label(), host))
		}
		for _, addr := range resolved[host] {
			// Resolvers may return IPv4 addresses in their IPv6-mapped form.
			addr = addr.Unmap()
			if !addr.IsValid() || addr.Zone() != "" {
				errs = append(errs, fmt.Errorf("rule %s: unusable address for host %s", r.Label(), host))
				continue
			}
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	slices.SortFunc(prefixes, func(a, b netip.Prefix) int {
		if order := a.Addr().Compare(b.Addr()); order != 0 {
			return order
		}
		return a.Bits() - b.Bits()
	})
	var entries []string
	for _, prefix := range slices.Compact(prefixes) {
		if prefix.IsSingleIP() {
			entries = append(entries, prefix.Addr().String())
		} else {
			entries = append(entries, prefix.String())
		}
	}
	return entries, nil
}

// writeRule writes one line, or two for icmp, which is another protocol in each address family.
func writeRule(out *bytes.Buffer, r rules.Rule) {
	switch r.Protocol {
	case rules.ICMP:
		writeLine(out, r, " inet proto icmp")
		writeLine(out, r, " inet6 proto icmp6")
	case rules.TCP:
		writeLine(out, r, " proto tcp")
	case rules.UDP:
		writeLine(out, r, " proto udp")
	default:
		writeLine(out, r, "")
	}
}

func writeLine(out *bytes.Buffer, r rules.Rule, protocol string) {
	action, direction := "block", "in"
	if r.Action == rules.Pass {
		action = "pass"
	}
	if r.Direction == rules.Out {
		direction = "out"
	}
	log, on := "", ""
	if r.Log == rules.LogOn {
		log = " log"
	}
	if !r.Interface.IsAny() {
		on = " on " + r.Interface.String()
	}
	remote := "any"
	if len(r.Remote) > 0 {
		remote = "<" + TableName(r.ID) + ">"
	}
	from, to := remote, "any"
	if r.Direction == rules.Out {
		from, to = "any", remote
	}
	// Ports are always those of the destination: local for in, remote for out.
	fmt.Fprintf(out, "%s %s%s quick%s%s from %s to %s%s label \"%s\"\n",
		action, direction, log, on, protocol, from, to, portList(r.Ports), r.ID)
}

func portList(ports []rules.PortRange) string {
	if len(ports) == 0 {
		return ""
	}
	var texts []string
	for _, p := range ports {
		text := fmt.Sprint(p.First())
		if p.First() != p.Last() {
			text = fmt.Sprintf("%d:%d", p.First(), p.Last())
		}
		if !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	return " port { " + strings.Join(texts, " ") + " }"
}
