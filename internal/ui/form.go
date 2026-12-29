// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/text"
)

// form edits one rule. Direction and action have no default in the model and none here: they decide
// what the rule does, so the user has to choose. The remote starts empty for the same reason.
type form struct {
	set    rules.Set
	at     int      // place of the rule in set, len(set.Rules) for a new one
	id     rules.ID // never changes, so the form does not show it
	fields []field
	focus  int
}

// field is a text to type or, with choices, a value to pick.
type field struct {
	name    rules.Field
	choices []string
	input   input // for a choice its text, empty when none was made
	initial string
	touched bool // errors are shown only after the user was here
}

// newForm edits the rule at a place of set. id is that of a new rule.
func newForm(set rules.Set, at int, id rules.ID) *form {
	f := &form{set: set, at: at, id: id}
	add := func(name rules.Field, value string, choices ...string) {
		f.fields = append(f.fields, field{name, choices, newInput(value), value, false})
	}
	var r rules.Rule
	var direction, action, remote string
	if at < len(set.Rules) {
		r = set.Rules[at]
		f.id = r.ID
		direction, action, remote = r.Direction.String(), r.Action.String(), rules.FormatRemote(r.Remote)
	}
	add(rules.FieldName, r.Name.String())
	add(rules.FieldDirection, direction, rules.In.String(), rules.Out.String())
	add(rules.FieldAction, action, rules.Pass.String(), rules.Block.String())
	add(rules.FieldState, r.State.String(), rules.Enabled.String(), rules.Disabled.String())
	add(rules.FieldProtocol, r.Protocol.String(),
		rules.AnyProtocol.String(), rules.TCP.String(), rules.UDP.String(), rules.ICMP.String())
	add(rules.FieldRemote, remote)
	add(rules.FieldPorts, rules.FormatPorts(r.Ports))
	add(rules.FieldInterface, r.Interface.String())
	add(rules.FieldLog, r.Log.String(), rules.LogOff.String(), rules.LogOn.String())
	add(rules.FieldNote, r.Note.String())
	return f
}

// hints say what a field means where its name does not.
var hints = map[rules.Field]string{
	rules.FieldName:      fmt.Sprintf("what you call the rule, up to %d characters", rules.MaxNameLength),
	rules.FieldRemote:    `the other side: any, or addresses, networks, host names`,
	rules.FieldPorts:     "all, or such as 22, 8000-8010. Local for in, remote for out",
	rules.FieldInterface: "any, or a name such as en0",
	rules.FieldNote:      "for you, pf never sees it",
}

// openForm edits the rule at a place of the draft, or adds one behind the last.
func (m *Model) openForm(at int) {
	f := newForm(m.set, at, m.newID())
	title := "<Add rule>"
	if at < len(m.set.Rules) {
		title = "<Edit " + m.set.Rules[at].Title() + ">"
	}
	w := &window{title: title, width: 78, lines: f.lines, cursor: f.cursor, paste: f.insert,
		foot: func(width int) []line {
			return []line{{}, centred(line{{"enter", shortcut}, {" save    ", quiet}, {"esc", shortcut}, {" cancel    ", quiet},
				{"tab", shortcut}, {" next field    ", quiet}, {"space", shortcut}, {" change a choice", quiet}}, width)}
		}}
	w.keys = func(msg tea.KeyPressMsg) (tea.Cmd, bool) { m.formKey(w, f, msg); return nil, true }
	m.open(w)
}

func (m *Model) formKey(w *window, f *form, msg tea.KeyPressMsg) {
	switch key := msg.String(); key {
	case "esc":
		if f.changed() {
			m.ask("<Leave the form>", "Leave the form and lose what you typed?", "Leave", func() { m.close(w) })
		} else {
			m.close(w)
		}
		return
	case "enter", "ctrl+s":
		m.saveForm(w, f)
		return
	case "tab", "down":
		f.move(1)
	case "shift+tab", "up":
		f.move(-1)
	default:
		f.edit(msg)
	}
	if rule, errs := f.rule(); len(errs) == 0 {
		m.warn(f.with(rule), f.at)
	}
}

func (m *Model) saveForm(w *window, f *form) {
	for i := range f.fields {
		f.fields[i].touched = true
	}
	rule, errs := f.rule()
	if len(errs) > 0 {
		f.focus = slices.IndexFunc(f.fields, func(field field) bool { return errs[field.name] != "" })
		m.message = failure("the rule is not saved, correct the marked fields.")
		return
	}
	next := f.with(rule)
	if m.accept(next) {
		m.close(w)
		if !slices.Contains(m.visible(), f.at) {
			m.setFilter("") // it would look as if the rule was lost
		}
		m.point(f.at)
		m.message = success(fmt.Sprintf("Rule %s is saved in the draft. Press A to apply it.", rule.Label()))
		m.warn(next, f.at)
	}
}

// with returns the set with the rule in its place.
func (f *form) with(rule rules.Rule) rules.Set {
	next := slices.Clone(f.set.Rules)
	if f.at < len(next) {
		next[f.at] = rule
	} else {
		next = append(next, rule)
	}
	return rules.Set{Rules: next}
}

func (f *form) changed() bool {
	return slices.ContainsFunc(f.fields, func(field field) bool { return field.input.String() != field.initial })
}

func (f *form) move(by int) {
	f.fields[f.focus].touched = true
	f.focus = (f.focus + by + len(f.fields)) % len(f.fields)
}

func (f *form) insert(s string) {
	if field := &f.fields[f.focus]; field.choices == nil {
		field.input.insert(s)
		field.touched = true
	}
}

// edit handles a key in the field with the focus.
func (f *form) edit(msg tea.KeyPressMsg) {
	field := &f.fields[f.focus]
	if field.choices != nil {
		field.pick(msg.String())
		return
	}
	field.input.press(msg)
	field.touched = field.touched || msg.Text != ""
}

func (f *field) pick(key string) {
	at, count := slices.Index(f.choices, f.input.String()), len(f.choices)
	switch key {
	case "space", "right":
		at = (at + 1) % count
	case "left":
		at = (max(at, 0) - 1 + count) % count
	default:
		return
	}
	f.input = newInput(f.choices[at])
}

// rule reads the fields. The errors are by field; without any, the rule is valid.
func (f *form) rule() (rules.Rule, map[rules.Field]string) {
	errs := map[rules.Field]string{}
	r := rules.Rule{
		ID:        f.id,
		Name:      read(f, errs, rules.FieldName, parseName),
		Direction: read(f, errs, rules.FieldDirection, rules.ParseDirection),
		Action:    read(f, errs, rules.FieldAction, rules.ParseAction),
		State:     read(f, errs, rules.FieldState, rules.ParseState),
		Protocol:  read(f, errs, rules.FieldProtocol, rules.ParseProtocol),
		Remote:    read(f, errs, rules.FieldRemote, rules.ParseRemote),
		Ports:     read(f, errs, rules.FieldPorts, rules.ParsePorts),
		Interface: read(f, errs, rules.FieldInterface, rules.ParseInterface),
		Log:       read(f, errs, rules.FieldLog, rules.ParseLog),
		Note:      read(f, errs, rules.FieldNote, rules.ParseNote),
	}
	report := func(field rules.Field, text string) {
		if errs[field] == "" {
			errs[field] = text
		}
	}
	var failed rules.Errors
	if errors.As(rules.CheckRule(r), &failed) {
		for _, e := range failed {
			report(e.Field, e.Message)
		}
	}
	if f.at == len(f.set.Rules) && r.Name == (rules.Name{}) {
		report(rules.FieldName, "is required") // older rules and those written by hand may go without
	}
	if f.at >= rules.MaxRules {
		report(rules.FieldName, fmt.Sprintf("there are already %d rules, more are not possible", rules.MaxRules))
	}
	return r, errs
}

// parseName forgives the space that is there while the user types the next word.
func parseName(s string) (rules.Name, error) { return rules.ParseName(strings.TrimSpace(s)) }

func read[T any](f *form, errs map[rules.Field]string, name rules.Field, parse func(string) (T, error)) T {
	i := slices.IndexFunc(f.fields, func(field field) bool { return field.name == name })
	value, err := parse(f.fields[i].input.String())
	if err != nil {
		errs[name] = err.Error()
	}
	return value
}

const (
	labelWidth = 13 // with the mark of the focus
	errorMark  = "Error: "
)

// lines shows one line per field. An error of a choice stands beside it, one of a text below it.
func (f *form) lines(width int) []line {
	out, _ := f.layout(width)
	return out
}

// cursor returns the place of the terminal cursor, or false in a choice.
func (f *form) cursor(width int) (x, y int, ok bool) {
	field := &f.fields[f.focus]
	if field.choices != nil {
		return 0, 0, false
	}
	_, y = f.layout(width)
	_, x = field.input.view(width - labelWidth - 1)
	return labelWidth + x, y, true
}

func (f *form) layout(width int) (out []line, at int) {
	_, errs := f.rule()
	for i := range f.fields {
		field := &f.fields[i]
		wrong := ""
		if field.touched {
			wrong = errs[field.name]
		}
		mark, look := "  ", plain
		if i == f.focus {
			mark, look, at = "> ", strong, len(out)
		}
		label := text.Fit(mark+string(field.name), labelWidth)
		if field.choices != nil {
			value := field.input.String()
			if value == "" {
				value = "(choose)"
			}
			if i == f.focus {
				value = "< " + value + " >"
			}
			shown := styled(look, label+value)
			if wrong != "" {
				shown = line{{label + text.Fit(value, 14), look}, {errorMark + wrong, bad}}
			}
			out = append(out, shown)
			continue
		}
		value, _ := field.input.view(width - labelWidth - 1)
		out = append(out, styled(look, label+value))
		if wrong != "" {
			out = append(out, line{{"    ", plain}, {errorMark + wrong, bad}})
		} else if i == f.focus && hints[field.name] != "" {
			out = append(out, styled(quiet, text.Fit("", labelWidth)+"("+hints[field.name]+")"))
		}
	}
	return out, at
}
