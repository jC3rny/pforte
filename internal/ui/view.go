// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/ui/text"
)

// The smallest terminal that shows everything.
const (
	minWidth  = 80
	minHeight = 24
)

const messageHeight = 2

// message is the answer to the last key, below the table. Its first word says what it is, the colour only
// repeats it.
type message struct {
	text  string
	style style
}

func failure(s string) message { return message{"Error: " + s, bad} }
func warning(s string) message { return message{"Warning: " + s, caution} }
func success(s string) message { return message{s, good} }

func (m *Model) fits() bool { return m.width >= minWidth && m.height >= minHeight }

// viewHeight is the height of the table with its border.
func (m *Model) viewHeight() int {
	height := m.height - headerHeight - messageHeight
	if m.prompt != nil {
		height -= promptHeight
	}
	return max(height, 3)
}

// textWidth is the room for text in the border of the status and of the anchors.
func (m *Model) textWidth() int { return m.width - 3 }

// View implements tea.Model.
func (m *Model) View() tea.View {
	// Up to the last line, so that the background is everywhere.
	view := tea.NewView(render(filled(m.frame(), m.height), m.width, m.height, m.looks()))
	view.AltScreen = true
	view.WindowTitle = "pforte"
	if x, y, ok := m.cursor(); ok {
		view.Cursor = tea.NewCursor(x, y)
	}
	return view
}

func (m *Model) cursor() (x, y int, ok bool) {
	switch w := m.top(); {
	case !m.fits():
	case m.prompting():
		return m.prompt.cursor(m.width), headerHeight + 1, true
	case w != nil && w.cursor != nil:
		p := m.place(w)
		if x, y, ok = w.cursor(p.width - 2*windowMargin); ok {
			return p.x + windowMargin + x, p.y + 1 + y, true
		}
	}
	return 0, 0, false
}

// frame puts header, prompt, table and message together, and the windows in front of them.
func (m *Model) frame() []line {
	if m.width <= 0 || m.height <= 0 {
		return nil // the size is not known yet
	}
	if !m.fits() {
		hint := fmt.Sprintf("pforte needs %dx%d, this terminal has %dx%d. Enlarge it, or ctrl-c quits.",
			minWidth, minHeight, m.width, m.height)
		if w := m.top(); w != nil && w.small != nil {
			hint = w.small() + hint
		}
		return wrapped(plain, hint, m.width)
	}
	frame := m.header()
	if m.prompt != nil {
		frame = append(frame, m.prompt.lines(m.width)...)
	}
	switch m.view {
	case viewStatus:
		frame = append(frame, m.pages("status", m.statusLines())...)
	case viewAnchors:
		title := "anchors"
		if m.status != nil {
			title = fmt.Sprintf("anchors[%d]", len(m.status.OtherAnchors))
		}
		frame = append(frame, m.pages(title, m.anchorLines())...)
	default:
		frame = append(frame, m.table()...)
	}
	frame = append(frame, m.messageLines()...)
	for _, w := range m.windows {
		m.draw(frame, w)
	}
	if m.prompting() { // also in front of its window
		copy(frame[headerHeight:], m.prompt.lines(m.width))
	}
	return frame
}

// pages is a view that only shows text.
func (m *Model) pages(title string, body []line) []line {
	height := m.viewHeight() - 2
	shown, position := m.pager.visible(body, height)
	return box(filled(shown, height), m.width, border, styled(heading, title), position)
}

func (m *Model) messageLines() []line {
	shown := text.Wrap(m.message.text, m.width-2)
	if len(shown) > messageHeight {
		shown = shown[:messageHeight]
		shown[messageHeight-1] = strings.TrimRight(text.Cut(shown[messageHeight-1], m.width-6), " ") + " ..."
	}
	out := make([]line, messageHeight)
	for i := range shown {
		out[i] = line{{" ", plain}, {shown[i], m.message.style}}
	}
	return out
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }
