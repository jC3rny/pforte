// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"strings"

	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/text"
)

const headerHeight = 4

// shortcuts are the keys in the header, in columns of headerHeight. The columns that do not fit are left
// out from the end, so the last one has what is least needed. The help has them all.
type shortcuts [][headerHeight][2]string

var (
	viewKeys  = [headerHeight][2]string{{"1", "Rules"}, {"2", "Status"}, {"3", "Anchors"}, {"?", "Help"}}
	rulesKeys = shortcuts{
		{{"A", "Apply"}, {"a", "Add"}, {"e", "Edit"}, {"d", "Detail"}},
		{{"space", "Toggle"}, {"ctrl-d", "Delete"}, {"J/K", "Move"}, {"/", "Filter"}},
		viewKeys,
		{{"r", "Read pf state"}, {":", "Command"}, {"esc", "Clear filter"}, {quitCommand, "Quit"}},
	}
	statusKeys = shortcuts{
		{{"r", "Read pf state"}, {":", "Command"}, {"esc", "Back to rules"}, {quitCommand, "Quit"}},
		viewKeys,
	}
)

// The logo takes the right end of the header, when the keys leave the room for it.
var logoLines = [headerHeight]string{` ___ ___ `, `| _ \ __|`, `|  _/ _| `, `|_| |_|  `}

const (
	logoWidth = 9
	logoLeast = 100 // columns of the terminal, so that it does not come and go with the view in a small one
)

// header has values on the left, keys behind them and the logo at the end.
func (m *Model) header() []line {
	values := [headerHeight]line{}
	widest := 0
	for i, v := range [][2]string{{"PF:", m.pfState()}, {"Draft:", m.draftState()}, {"Rules:", m.ruleCount()}} {
		values[i] = line{{text.Fit(" "+v[0], 8), label}, {" ", plain}, {v[1], strong}}
		widest = max(widest, values[i].width())
	}
	out := make([]line, headerHeight)
	for i := range out {
		out[i] = append(values[i], span{strings.Repeat(" ", widest-values[i].width()), plain})
	}
	keys := rulesKeys
	if m.view != viewRules {
		keys = statusKeys
	}
	used := widest
	for _, column := range keys {
		name, does := 0, 0
		for _, k := range column {
			name, does = max(name, len(k[0])+2), max(does, len(k[1]))
		}
		wide := 3 + name + 1 + does
		if used+wide > m.width {
			break
		}
		used += wide
		for i, k := range column {
			look := shortcut
			if k[0] >= "1" && k[0] <= "9" {
				look = digit
			}
			out[i] = append(out[i], span{"   ", plain}, span{text.Fit("<"+k[0]+">", name+1), look}, span{text.Fit(k[1], does), quiet})
		}
	}
	if gap := m.width - used - logoWidth - 1; m.width >= logoLeast && gap >= 3 {
		for i := range out {
			out[i] = append(out[i], span{strings.Repeat(" ", gap), plain}, span{logoLines[i], logo})
		}
	}
	return out
}

func (m *Model) pfState() string {
	switch {
	case m.status == nil:
		return "unknown, r asks"
	case m.status.PF.Enabled:
		return "on"
	default:
		return "off"
	}
}

func (m *Model) draftState() string {
	d := m.difference()
	n := len(d.Added) + len(d.Removed) + len(d.Changed) + len(d.Moved)
	switch {
	case m.unusable():
		return "not loaded"
	case m.confirmed.err != nil:
		return "confirmed rules unreadable"
	case n == 0:
		return "same as confirmed"
	case n == 1:
		return "1 change not applied"
	default:
		return fmt.Sprintf("%d changes not applied", n)
	}
}

func (m *Model) ruleCount() string {
	off := 0
	for _, r := range m.set.Rules {
		if r.State == rules.Disabled {
			off++
		}
	}
	return fmt.Sprintf("%d, %d disabled", len(m.set.Rules), off)
}
