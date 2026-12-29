// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import "fmt"

// Risk is a kind of warning.
type Risk uint8

const (
	// RiskFinalPass: a pass rule is final for all of pf, not only for the rules of pforte.
	RiskFinalPass Risk = iota + 1
	// RiskNeighbourDiscovery: a block rule also covers the messages that IPv6 needs to work.
	RiskNeighbourDiscovery
	// RiskNeverApplies: an earlier rule takes everything that this one matches.
	RiskNeverApplies
	// RiskTooLate: an earlier pass rule lets every new connection through that this block rule matches.
	RiskTooLate
)

// Warning is a possible surprise in a valid rule set.
type Warning struct {
	Rule ID
	Risk Risk
	By   ID // the earlier rule, of RiskNeverApplies and RiskTooLate

	rule, by string // how the reader knows them
}

// Order reports whether another order of the rules would help.
func (w Warning) Order() bool { return w.Risk == RiskNeverApplies || w.Risk == RiskTooLate }

func (w Warning) String() string {
	switch w.Risk {
	case RiskFinalPass:
		return fmt.Sprintf("rule %s: a pass rule is final, it can bypass later rules of other software, for example a VPN kill switch", w.rule)
	case RiskNeighbourDiscovery:
		return fmt.Sprintf("rule %s: it also blocks ICMPv6 neighbour discovery, IPv6 may stop working on this machine", w.rule)
	case RiskNeverApplies:
		return fmt.Sprintf("rule %s never applies, %s above it already covers the same traffic", w.rule, w.by)
	case RiskTooLate:
		return fmt.Sprintf("rule %s blocks no new connection, %s above it already passes the same traffic", w.rule, w.by)
	default:
		return fmt.Sprintf("rule %s: unknown risk", w.rule)
	}
}

// Warnings returns what the user should know before loading the set, in the order of the rules, at most
// one per rule. Disabled rules have none. What a rule would do does not matter when it comes too late.
func Warnings(s Set) []Warning {
	var warnings []Warning
	extents := make([]extent, 0, len(s.Rules))
	for _, r := range s.Rules {
		extents = append(extents, newExtent(r))
		if r.State != Enabled {
			continue
		}
		w := Warning{Rule: r.ID, rule: s.Label(r)}
		late, ok := coverOf(extents)
		switch {
		case ok:
			by := s.Rules[late.by]
			w.Risk, w.By, w.by = late.risk, by.ID, s.numbered(late.by)
		case r.Action == Pass:
			w.Risk = RiskFinalPass
		case len(r.Remote) == 0 && (r.Protocol == AnyProtocol || r.Protocol == ICMP):
			w.Risk = RiskNeighbourDiscovery
		default:
			continue
		}
		warnings = append(warnings, w)
	}
	return warnings
}
