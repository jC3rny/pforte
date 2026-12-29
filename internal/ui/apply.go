// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jC3rny/pforte/internal/rules"
)

func (m *Model) openApply() {
	if w := m.applyWindow(); w != nil {
		m.open(w)
	}
}

const applyCancel = 1 // the choice

// applyWindow shows what an apply would change. It compares what is on the disk now, not what was read
// some time ago. Without a usable draft it says so itself and returns nil.
func (m *Model) applyWindow() *window {
	m.loadConfirmed()
	if !m.refreshDraft() {
		return nil
	}
	if !m.draft.Exists() {
		m.fail("There is no draft yet, add a rule first.")
		return nil
	}
	return &window{
		title: "<Apply>", width: 92, lines: m.applyLines,
		choices: []choice{{"", "OK", m.startApply}, applyCancel: {"esc", "Cancel", nothing}},
	}
}

func (m *Model) applyLines(width int) []line {
	var out []line
	add := func(s style, format string, args ...any) {
		out = append(out, wrapped(s, fmt.Sprintf(format, args...), width)...)
	}
	switch {
	case m.confirmed.err != nil:
		add(bad, "Error: the confirmed rules in %s cannot be read, so every rule counts as added. Applying replaces that file.\n%s",
			m.options.Confirmed, indent(m.confirmed.err.Error()))
	case !m.confirmed.exists:
		add(plain, "There are no confirmed rules yet, the first apply creates them.")
	}
	out = append(out, line{})
	d := m.difference()
	if d.Empty() {
		add(strong, "No difference. Applying loads the same rules again.")
	}
	// Both sets, because a removed rule may have the name of another one that is added.
	all := rules.Set{Rules: slices.Concat(m.set.Rules, m.confirmed.set.Rules)}
	for _, r := range d.Added {
		add(good, "+ %s: %s", all.Label(r), describe(r))
	}
	for _, r := range d.Removed {
		add(block, "- %s: %s", all.Label(r), describe(r))
	}
	for _, c := range d.Changed {
		for _, f := range c.Fields {
			add(caution, "~ %s: %s %s -> %s", all.Label(c.After), f, value(c.Before, f), value(c.After, f))
		}
	}
	for _, move := range d.Moved {
		// Numbers alone can be the same before and after, when other rules came or went.
		place := "now first"
		if move.To > 0 {
			place = "now after " + all.Label(m.set.Rules[move.To-1])
		}
		add(caution, "> %s: %s, number %d (was number %d)", all.Label(m.set.Rules[move.To]), place, move.To+1, move.From+1)
	}
	if warnings := rules.Warnings(m.set); len(warnings) > 0 {
		out = append(out, line{})
		for _, w := range warnings {
			add(caution, "! %s", warningText(w))
		}
	}
	if d.OnlyLabels() {
		add(quiet, "\nOnly names or notes change, and pf gets neither. While it has the confirmed rules, it stays as it is: OK saves the change with sudo, without a countdown. Otherwise OK loads the rules as usual.")
	} else {
		add(quiet, "\nOK loads the rules with sudo. They stay only if you confirm them within 30 seconds.")
	}
	return out
}

// describe is what a rule does as a sentence, with every field that is not at its default.
func describe(r rules.Rule) string {
	parts := []string{r.Direction.String(), r.Action.String()}
	if r.Protocol != rules.AnyProtocol {
		parts = append(parts, r.Protocol.String())
	}
	side := "to"
	if r.Direction == rules.In {
		side = "from"
	}
	parts = append(parts, side, rules.FormatRemote(r.Remote))
	if len(r.Ports) > 0 {
		parts = append(parts, "ports", rules.FormatPorts(r.Ports))
	}
	if !r.Interface.IsAny() {
		parts = append(parts, "on", r.Interface.String())
	}
	if r.Log == rules.LogOn {
		parts = append(parts, "(log)")
	}
	if r.State == rules.Disabled {
		parts = append(parts, "(disabled)")
	}
	if note := r.Note.String(); note != "" {
		parts = append(parts, "- "+note)
	}
	return strings.Join(parts, " ")
}

func value(r rules.Rule, f rules.Field) string {
	switch f {
	case rules.FieldName:
		return fmt.Sprintf("%q", r.Name)
	case rules.FieldDirection:
		return r.Direction.String()
	case rules.FieldAction:
		return r.Action.String()
	case rules.FieldState:
		return r.State.String()
	case rules.FieldProtocol:
		return r.Protocol.String()
	case rules.FieldRemote:
		return rules.FormatRemote(r.Remote)
	case rules.FieldPorts:
		return rules.FormatPorts(r.Ports)
	case rules.FieldInterface:
		return r.Interface.String()
	case rules.FieldLog:
		return r.Log.String()
	case rules.FieldNote:
		return fmt.Sprintf("%q", r.Note)
	default:
		return ""
	}
}
