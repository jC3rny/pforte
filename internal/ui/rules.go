// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jC3rny/pforte/internal/rules"
)

// list is the cursor in the visible rules and the first of them in the table.
type list struct{ at, offset int }

// keep puts the cursor back into a list that may have become shorter.
func (l *list) keep(total int) { l.at = min(max(l.at, 0), max(total-1, 0)) }

// visible returns the places in the draft of the rules that pass the filter. Everything that works on the
// rule under the cursor goes through it, so it always hits the rule that is shown.
func (m *Model) visible() []int {
	var out []int
	wanted := strings.ToLower(m.filter)
	for i, r := range m.set.Rules {
		row := ruleCells(i, r)
		if strings.Contains(strings.ToLower(strings.Join(append(row[colName:], r.ID.String(), r.Note.String()), " ")), wanted) {
			out = append(out, i)
		}
	}
	return out
}

// setFilter keeps the cursor on its rule as long as that one is visible.
func (m *Model) setFilter(filter string) {
	before, visible := -1, m.visible()
	if m.list.at < len(visible) {
		before = visible[m.list.at]
	}
	m.filter = filter
	m.point(before)
}

// point moves the cursor to a rule by its place in the draft, if it is visible.
func (m *Model) point(at int) {
	visible := m.visible()
	if i := slices.Index(visible, at); i >= 0 {
		m.list.at = i
	}
	m.list.keep(len(visible))
}

// use takes over a set that is on the disk.
func (m *Model) use(set rules.Set) {
	m.set = set
	m.list.keep(len(m.visible()))
}

func (m *Model) rulesKey(key string) {
	switch key {
	case "a":
		m.openForm(len(m.set.Rules))
		return
	case "A":
		m.openApply()
		return
	case "/":
		m.openPrompt('/')
		return
	case "esc":
		m.setFilter("")
		return
	}
	visible := m.visible()
	if len(visible) == 0 {
		return
	}
	at := visible[m.list.at]
	switch key {
	case "space":
		m.toggle(at)
	case "e":
		m.openForm(at)
	case "d", "enter":
		m.openDetail(at)
	case "ctrl+d":
		r := m.set.Rules[at]
		m.ask("<Delete>", fmt.Sprintf("Delete rule %d (%s) from the draft?", at+1, r.Label()), "Delete", func() { m.remove(r) })
	case "J", "shift+down":
		m.move(at, at+1)
	case "K", "shift+up":
		m.move(at, at-1)
	default:
		m.list.at = scrolled(key, m.list.at, len(visible), m.tableRows())
		m.list.keep(len(visible))
	}
}

func (m *Model) toggle(at int) {
	next := rules.Set{Rules: slices.Clone(m.set.Rules)}
	rule := &next.Rules[at]
	if rule.State == rules.Enabled {
		rule.State = rules.Disabled
	} else {
		rule.State = rules.Enabled
	}
	if m.accept(next) {
		m.message = success(fmt.Sprintf("Rule %s is %s in the draft.", rule.Label(), rule.State))
		m.warn(next, at)
	}
}

func (m *Model) remove(rule rules.Rule) {
	next := slices.DeleteFunc(slices.Clone(m.set.Rules), func(r rules.Rule) bool { return r.ID == rule.ID })
	if m.accept(rules.Set{Rules: next}) {
		m.message = success(fmt.Sprintf("Rule %s was deleted from the draft.", rule.Label()))
	}
}

func (m *Model) move(from, to int) {
	if m.filter != "" {
		m.message = warning("rules cannot be moved while a filter hides some of them: the order decides which rule wins. Press esc to clear the filter.")
		return
	}
	if to < 0 || to >= len(m.set.Rules) {
		return
	}
	next := rules.Set{Rules: slices.Clone(m.set.Rules)}
	next.Rules[from], next.Rules[to] = next.Rules[to], next.Rules[from]
	if m.accept(next) {
		m.point(to)
		m.message = success(fmt.Sprintf("Rule %s is number %d now. The first matching rule wins.", next.Rules[to].Label(), to+1))
		if w, ok := warningAbout(next, to); ok && w.Order() {
			m.message = warning(warningText(w)) // the others have nothing to do with the move
		}
	}
}
