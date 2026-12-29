// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/ui/privileged"
)

// stuck stays until the user types a word, because the machine may be cut off and the command in it is
// the way back. It is also printed when the UI ends before that. Commands are not indented, so that they fit into one
// line of the smallest terminal.
func (m *Model) stuck(e report.Event, printed string) *window {
	words := privileged.Stuck.String()
	repair := "Run this in another terminal:\n\n" + e.Command
	switch e.Repair {
	case report.RepairRestore:
		repair = "Bring the previous rules back in another terminal with:\n\n" + e.Command +
			"\n\nIf that does not help, take all rules of pforte out of pf with:\n\nsudo " + m.options.Runner.Helper + " off"
	case report.RepairOff:
		repair = "The previous rules are lost with the record of that apply. Take all rules of pforte out of pf in another terminal, " +
			"and then load the confirmed ones:\n\n" + e.Command + "\nsudo " + m.options.Runner.Helper + " boot"
	default: // no event: what was printed is all there is
		if e.Command == "" {
			repair = "Run the command above in another terminal."
		}
	}
	content := words + "\n\n" + printed + "\n\n" + repair
	if e.Command != "" {
		content = words + "\n\n" + repair + "\n\npfortectl said:\n" + printed
	}
	var word input
	const ask = "Type ok when you have done that: "
	w := &window{title: "<The rollback failed>", look: alarm, width: 100, farewell: content,
		lines: func(width int) []line { return wrapped(plain, content, width) },
		foot:  func(int) []line { return []line{{}, {{ask, strong}, {word.String(), plain}}} },
		small: func() string {
			return words + " To see the command that repairs it, enlarge the terminal, or quit with ctrl-c, which prints it. "
		},
	}
	w.cursor = func(width int) (int, int, bool) {
		return len(ask) + word.at, m.place(w).shown + 1, true
	}
	w.keys = func(msg tea.KeyPressMsg) (tea.Cmd, bool) {
		switch {
		case msg.String() == "enter" && strings.TrimSpace(word.String()) == "ok":
			m.close(w)
			m.rollbackFailed = true
			return nil, true
		case msg.Text != "" && len(word.runes) < 8, msg.String() == "backspace", msg.String() == "ctrl+u":
			word.press(msg)
			return nil, true
		}
		return nil, msg.Text != ""
	}
	return w
}
