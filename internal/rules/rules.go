// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package rules is the rule model of pforte: types, strict JSON decoding, stable encoding,
// validation and the difference between two rule sets. It is pure and uses the standard library only.
//
// Two ways lead to a Rule. [Decode] reads a whole rules.json. A form builds a Rule from the Parse
// functions, one per field, and checks the fields against each other with [CheckRule]. The types with
// unexported fields ([ID], [Name], [Target], [PortRange], [Interface], [Note]) can only be made by their Parse
// function, so a value of them never holds text that was not checked. For every field with a default
// the zero value is that default, so Rule{} plus ID, Direction and Action is a complete rule.
package rules

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
)

// Limits of a rule set. They keep the work bounded for the code that runs as root.
const (
	Version        = 1       // the only supported value of "version"
	MaxFileBytes   = 1 << 20 // size of rules.json
	MaxRules       = 256
	MaxRemotes     = 256 // entries of one remote list
	MaxPorts       = 32  // entries of one port list; pf makes a rule of each
	MaxIDLength    = 29  // pf table names have at most 31 characters, "r_" takes two
	MaxNameLength  = 60  // characters
	MaxNoteLength  = 200 // characters
	maxIfaceLength = 15
)

// Set is an ordered list of rules. The first matching rule wins.
type Set struct {
	Rules []Rule
}

// Rule is one firewall rule.
type Rule struct {
	ID        ID
	Name      Name
	Direction Direction
	Action    Action
	State     State
	Protocol  Protocol
	Remote    []Target    // the other side; empty means any
	Ports     []PortRange // local for In, remote for Out; empty means all
	Interface Interface
	Log       Log
	Note      Note
}

// Equal reports whether two rules have the same value in every field.
func (r Rule) Equal(other Rule) bool { return len(changedFields(r, other)) == 0 }

// Title is the name of the rule, or its id when it has none.
func (r Rule) Title() string {
	if r.Name == (Name{}) {
		return r.ID.String()
	}
	return r.Name.String()
}

// Label is the title inside a sentence.
func (r Rule) Label() string { return label(r.ID, r.Name) }

// label puts quotes around a name: they show where it ends and that it is no id.
func label(id ID, name Name) string {
	if name == (Name{}) {
		return id.String()
	}
	return strconv.Quote(name.String())
}

// Label is Rule.Label for a reader who has to find the rule in the set. Names need not be unique: where
// another rule has the same one, the id follows.
func (s Set) Label(r Rule) string {
	text := r.Label()
	same := func(other Rule) bool { return other.ID != r.ID && other.Name == r.Name }
	if r.Name != (Name{}) && slices.ContainsFunc(s.Rules, same) {
		text += " (" + r.ID.String() + ")"
	}
	return text
}

// numbered is Label with the number that the rule has for a reader, who counts from one.
func (s Set) numbered(at int) string {
	r := s.Rules[at]
	if r.Name == (Name{}) {
		return fmt.Sprintf("rule %d (%s)", at+1, r.ID)
	}
	return fmt.Sprintf("rule %d %s", at+1, s.Label(r))
}

// Hosts returns the host names that the enabled rules need resolved, sorted, each once.
func (s Set) Hosts() []string {
	var hosts []string
	for _, r := range s.Rules {
		if r.State != Enabled {
			continue
		}
		for _, t := range r.Remote {
			if host, ok := t.Host(); ok {
				hosts = append(hosts, host)
			}
		}
	}
	slices.Sort(hosts)
	return slices.Compact(hosts)
}

// ID identifies a rule for as long as it exists. It is also the pf label and, behind a prefix, the pf table
// name.
type ID struct{ text string }

func (id ID) String() string { return id.text }

// Name is what the user calls a rule. It never reaches pf.
type Name struct{ text string }

func (n Name) String() string { return n.text }

// Target is one entry of a remote list: an address, a network or a host name.
type Target struct {
	prefix netip.Prefix // set for an address or network
	host   string       // set for a host name
}

// Prefix returns the network, or false for a host name. An address is a network of one address.
func (t Target) Prefix() (netip.Prefix, bool) { return t.prefix, t.prefix.IsValid() }

// Host returns the lower-case host name, or false for an address or network.
func (t Target) Host() (string, bool) { return t.host, t.host != "" }

func (t Target) String() string {
	switch {
	case t.host != "":
		return t.host
	case t.prefix.IsSingleIP():
		return t.prefix.Addr().String()
	default:
		return t.prefix.String()
	}
}

// PortRange is a range of ports, a single port when both ends are the same.
type PortRange struct{ first, last uint16 }

func (p PortRange) First() uint16 { return p.first }
func (p PortRange) Last() uint16  { return p.last }

// Interface is a network interface name. The zero value means any interface.
type Interface struct{ name string }

func (i Interface) IsAny() bool { return i.name == "" }

func (i Interface) String() string {
	if i.IsAny() {
		return wordAny
	}
	return i.name
}

// Note is free text for the reader of the rules. It never reaches pf.
type Note struct{ text string }

func (n Note) String() string { return n.text }
