// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package pf

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// Live is the content of the anchor as pf shows it.
type Live struct {
	Rules  string // as printed by pfctl -s rules
	Tables []Table
}

// Table is one table of the anchor. Entries are in the order and form of [Table.Same].
type Table struct {
	Name    string
	Entries []string
}

// Empty reports whether there is neither a rule nor a table.
func (l Live) Empty() bool { return l.Rules == "" && len(l.Tables) == 0 }

// Text is the content in the form that pfctl loads.
func (l Live) Text() []byte {
	var text strings.Builder
	for _, table := range l.Tables {
		fmt.Fprintf(&text, "table <%s> { %s }\n", table.Name, strings.Join(table.Entries, " "))
	}
	text.WriteString(l.Rules)
	return []byte(text.String())
}

// Live reads the rules and tables of the anchor. An anchor that does not exist is empty; whether it
// exists is looked up first, because pfctl reports it like any other failure.
func (c *Client) Live(ctx context.Context) (Live, error) {
	names, err := c.anchors(ctx)
	if err != nil || !slices.Contains(names, Anchor) {
		return Live{}, err
	}
	out, err := c.inAnchor(ctx, nil, "-s", "rules")
	if err != nil {
		return Live{}, err
	}
	live := Live{Rules: out.Stdout}
	if out, err = c.inAnchor(ctx, nil, "-s", "Tables"); err != nil {
		return Live{}, err
	}
	for line := range strings.Lines(out.Stdout) {
		name, _, _ := strings.Cut(strings.TrimSpace(line), "\t") // the anchor may follow
		if !validTable(name) {
			return Live{}, errors.New("pfctl printed something that is not a table name")
		}
		shown, err := c.inAnchor(ctx, nil, "-t", name, "-T", "show")
		if err != nil {
			return Live{}, err
		}
		entries, err := parseEntries(shown.Stdout)
		if err != nil {
			return Live{}, fmt.Errorf("table %s: %w", name, err)
		}
		live.Tables = append(live.Tables, Table{name, entries})
	}
	return live, nil
}

// Shows checks that a ruleset that was just loaded is there. It protects from a pfctl that prints
// something this package does not understand: then a snapshot of the anchor would be wrong too.
func (l Live) Shows(text []byte) error {
	if want, got := labels(string(text)), labels(l.Rules); !slices.Equal(want, got) {
		return fmt.Errorf("pf does not show the rules that were just loaded: %d expected, %d found", len(want), len(got))
	}
	return nil
}

// labels lists the labels of rules in their order. pf makes several rules of one with several ports,
// so equal labels in a row count once.
func labels(rules string) []string {
	var found []string
	for line := range strings.Lines(rules) {
		if _, after, ok := strings.Cut(line, ` label "`); ok {
			label, _, _ := strings.Cut(after, `"`)
			found = append(found, label)
		}
	}
	return slices.Compact(found)
}

// validTable accepts the names pforte makes and other plain names, but nothing that pf text or
// pfctl options could mistake for something else.
func validTable(name string) bool {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.'
	}
	return name != "" && len(name) <= 31 && name[0] != '-' &&
		!strings.ContainsFunc(name, func(r rune) bool { return !plain(r) })
}

func parseEntries(text string) ([]string, error) {
	var entries []string
	for _, field := range strings.Fields(text) {
		address, negated := strings.CutPrefix(field, "!")
		var canonical string
		if prefix, err := netip.ParsePrefix(address); err == nil {
			canonical = prefix.String()
			if prefix.IsSingleIP() {
				canonical = prefix.Addr().String()
			}
		} else if addr, err := netip.ParseAddr(address); err == nil && addr.Zone() == "" {
			canonical = addr.String()
		} else {
			return nil, errors.New("pfctl printed something that is not an address")
		}
		if negated {
			canonical = "!" + canonical
		}
		entries = append(entries, canonical)
	}
	slices.Sort(entries)
	return slices.Compact(entries), nil
}

// Same reports whether the table holds exactly entries, in any order.
func (t Table) Same(entries []string) bool {
	sorted := slices.Clone(entries)
	slices.Sort(sorted)
	return slices.Equal(t.Entries, slices.Compact(sorted))
}
