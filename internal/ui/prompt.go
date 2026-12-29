// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/ui/text"
)

// prompt is the input between the header and the table: a filter behind "/", a command behind ":".
type prompt struct {
	kind   rune
	input  input
	window *window // in front of which it was opened, or nil
}

// quitCommand ends the UI. One key alone does not, it is too easy to hit.
const quitCommand = ":q"

// quitKey answers the keys that are about the end of the UI and reports whether it was one of them.
func (m *Model) quitKey(key string) bool {
	switch key {
	case "q":
		m.message = message{"Type " + quitCommand + " to quit.", caution}
	case ":":
		m.openPrompt(':')
	default:
		return false
	}
	return true
}

// prompting reports whether the prompt has the keys. A window that has opened since then goes first.
func (m *Model) prompting() bool { return m.prompt != nil && m.prompt.window == m.top() }

const promptHeight = 3

func (m *Model) openPrompt(kind rune) {
	m.prompt = &prompt{kind: kind, window: m.top()}
	if kind == '/' {
		m.prompt.input = newInput(m.filter)
	}
}

func (m *Model) promptKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.prompt
	switch msg.String() {
	case "esc":
		m.prompt = nil
		if p.kind == '/' {
			m.setFilter("")
		}
		return nil
	case "enter":
		m.prompt = nil
		if p.kind == ':' {
			return m.command(p.input.String(), p.window != nil)
		}
		return nil
	default:
		p.input.press(msg)
	}
	m.typed()
	return nil
}

// typed applies the filter while the user types it.
func (m *Model) typed() {
	if m.prompt.kind == '/' {
		m.setFilter(m.prompt.input.String())
	}
}

// command runs what was typed behind ":". In front of a window that needs a decision only quit makes sense.
func (m *Model) command(name string, quitOnly bool) tea.Cmd {
	if quitOnly && name != "" && name != "q" && name != "quit" {
		m.message = warning("only " + quitCommand + " works here, or a choice in the window.")
		return nil
	}
	switch name {
	case "":
	case "rules":
		m.show(viewRules)
	case "status":
		m.show(viewStatus)
	case "anchors":
		m.show(viewAnchors)
	case "help":
		m.openHelp()
	case "q", "quit":
		return tea.Quit
	default:
		m.message = failure("there is no command " + text.Cut(name, 20) + ". There are rules, status, anchors, help and quit.")
	}
	return nil
}

func (p *prompt) lines(width int) []line {
	shown, _ := p.input.view(width - 5)
	return box([]line{{{" " + string(p.kind), shortcut}, {shown, plain}}}, width, border, nil, "")
}

// cursor returns the cell of the terminal cursor in the only line.
func (p *prompt) cursor(width int) int {
	_, x := p.input.view(width - 5)
	return 3 + x
}
