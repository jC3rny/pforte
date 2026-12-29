// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"strings"

	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/text"
)

// Columns of the rules, after the mark of the cursor.
const (
	colNumber = iota
	colName
	colState
	colDirection
	colAction
	colProtocol
	colRemote
	colPorts
	colInterface
	columnCount
)

type cells [columnCount]string

var titles = cells{"#", "NAME", "STATE", "DIR", "ACTION", "PROTO", "REMOTE", "PORTS", "IFACE"}

func ruleCells(i int, r rules.Rule) cells {
	return cells{fmt.Sprint(i + 1), r.Title(), r.State.String(), r.Direction.String(), r.Action.String(),
		r.Protocol.String(), rules.FormatRemote(r.Remote), rules.FormatPorts(r.Ports), r.Interface.String()}
}

// squeeze says which columns give up cells when the window is narrow, in this order and down to these
// widths. The detail of a rule shows everything.
var squeeze = [][2]int{{colRemote, 18}, {colPorts, 10}, {colName, 14}, {colRemote, 13}, {colInterface, 7}, {colPorts, 7}, {colName, 10}}

// layout has the width of each column and the gap between two of them.
type layout struct {
	widths [columnCount]int
	gap    int
}

// newLayout makes every column as wide as its content, so what is not needed is left at the right end of
// the window and not in the middle of the row.
func newLayout(rows []cells, room int) layout {
	var l layout
	for _, row := range append(rows, titles) {
		for i, cell := range row {
			l.widths[i] = max(l.widths[i], text.Width(text.Clean(cell)))
		}
	}
	missing := func() int {
		used := (columnCount - 1) * l.gap
		for _, w := range l.widths {
			used += w
		}
		return used - room
	}
	l.gap = 3
	if missing() > 0 {
		l.gap = 2
	}
	// Rather shorter texts than columns that touch each other.
	for _, s := range squeeze {
		if over := missing(); over > 0 {
			l.widths[s[0]] = min(l.widths[s[0]], max(s[1], l.widths[s[0]]-over))
		}
	}
	if missing() > 0 {
		l.gap = 1
	}
	return l
}

// row returns the text of each column with the gap behind it, if another one follows.
func (l layout) row(row cells) [columnCount]string {
	var out [columnCount]string
	for i, cell := range row {
		out[i] = text.Fit(cell, l.widths[i])
		if i == colNumber {
			out[i] = strings.Repeat(" ", max(l.widths[i]-text.Width(cell), 0)) + cell
		}
		if i < columnCount-1 {
			out[i] += strings.Repeat(" ", l.gap)
		}
	}
	return out
}

// Lines of the table besides the rules: the border and the column titles.
const tableFrame = 3

// tableRows is how many rules fit.
func (m *Model) tableRows() int { return max(m.viewHeight()-tableFrame, 1) }

// table shows the rules that pass the filter.
func (m *Model) table() []line {
	visible := m.visible()
	count, end := fmt.Sprint(len(m.set.Rules)), "]"
	if m.filter != "" {
		count, end = fmt.Sprintf("%d/%d", len(visible), len(m.set.Rules)), "] </"+m.filter+">"
	}
	return box(m.tableBody(visible), m.width, border, line{{"rules[", heading}, {count, counter}, {end, heading}}, m.tableNote(len(visible)))
}

func (m *Model) tableNote(total int) string {
	if rows := m.tableRows(); total > rows {
		return fmt.Sprintf("%d-%d of %d", m.list.offset+1, m.list.offset+rows, total)
	}
	return ""
}

func (m *Model) tableBody(visible []int) []line {
	height := m.tableRows()
	switch {
	case m.unusable():
		return make([]line, height+1)
	case len(m.set.Rules) == 0:
		return filled(lines(plain, "", " The draft has no rules. Press a to add one.", "",
			" What no rule matches is left to the rest of pf."), height+1)
	case len(visible) == 0:
		return filled(lines(plain, "", " No rule matches the filter. Press esc to clear it."), height+1)
	}
	// The widths come from all rules, so that they do not jump while the user scrolls or types a filter.
	all := make([]cells, len(m.set.Rules))
	for i, r := range m.set.Rules {
		all[i] = ruleCells(i, r)
	}
	const mark = 2 // cells before the first column
	columns := newLayout(all, m.width-2-mark-1)
	title := columns.row(titles)
	out := []line{{{"  " + strings.Join(title[:], ""), strong}}}
	// The window follows the cursor.
	m.list.offset = max(min(m.list.offset, m.list.at, len(visible)-height), m.list.at-height+1, 0)
	for i := m.list.offset; i < min(m.list.offset+height, len(visible)); i++ {
		out = append(out, ruleLine(columns.row(all[visible[i]]), m.set.Rules[visible[i]], i == m.list.at))
	}
	return filled(out, height+1)
}

func ruleLine(row [columnCount]string, r rules.Rule, cursor bool) line {
	switch {
	case cursor: // one style from border to border
		look := selected
		if r.State == rules.Disabled {
			look = dimmed
		}
		return line{{"> " + strings.Join(row[:], ""), look}}
	case r.State == rules.Disabled:
		return line{{"  " + strings.Join(row[:], ""), disabled}}
	}
	action := block
	if r.Action == rules.Pass {
		action = pass
	}
	return line{{"  " + strings.Join(row[:colAction], ""), enabled}, {row[colAction], action},
		{strings.Join(row[colAction+1:], ""), enabled}}
}

// filled adds empty lines up to height.
func filled(l []line, height int) []line {
	for len(l) < height {
		l = append(l, line{})
	}
	return l
}
