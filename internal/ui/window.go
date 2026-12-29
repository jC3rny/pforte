// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/ui/text"
)

// window stands in front of the table and gets all keys until it is closed. Windows can lie on top of
// each other: a question in front of the form that it is about.
type window struct {
	title string
	look  style // of the border
	width int   // wanted, a small terminal gives less
	// lines is the content. It scrolls when it is longer than the terminal.
	lines func(width int) []line
	// foot is always visible below the content, nil for the keys of the choices.
	foot func(width int) []line
	// keys gets every key first and tells whether that was all, nil when only the choices count.
	keys func(msg tea.KeyPressMsg) (tea.Cmd, bool)
	// paste gets pasted text, nil ignores it.
	paste func(string)
	// cursor is the place of the terminal cursor: a cell and a line of content and foot together.
	cursor func(width int) (x, y int, ok bool)

	choices []choice
	// focus is the choice that enter takes, as a button. With noFocus every choice has a key of its own.
	focus int
	pager pager
	// small is what a terminal that is too small for the window must show of it, nil for nothing.
	small func() string
	// farewell is printed when the UI ends while the window is open.
	farewell string
	// unusable says that there is no draft that could be shown behind the window.
	unusable bool
}

const noFocus = -1

type choice struct {
	key   string // of a window without buttons, and esc also with buttons
	label string
	do    func() tea.Cmd // the window is closed before it runs
}

// settle is how long nothing must have been typed when a window has opened by itself. What comes earlier
// was meant for whatever was on the screen before.
const settle = 300 * time.Millisecond

// open puts a window in front, but never in front of a running apply: its window has the only answer that
// keeps the rules and the key that rolls them back. Others wait behind it until it has ended.
func (m *Model) open(w *window) {
	at := len(m.windows)
	if m.apply != nil && w != m.apply.window {
		at = max(slices.Index(m.windows, m.apply.window), 0)
	}
	m.windows = slices.Insert(m.windows, at, w)
}

// openBelow puts a question back behind the window that says why it is asked again.
func (m *Model) openBelow(w *window) {
	m.windows = slices.Insert(m.windows, max(len(m.windows)-1, 0), w)
}

// interrupt opens a window that is not the answer to a key.
func (m *Model) interrupt(w *window) {
	m.open(w)
	if m.top() == w {
		m.deafUntil = m.now().Add(settle)
	}
}

// deaf drops keys for a window that the user cannot have seen yet. Each one starts the time again, so the
// rest of a word goes with its beginning.
func (m *Model) deaf() bool {
	if now := m.now(); now.Before(m.deafUntil) {
		m.deafUntil = now.Add(settle)
		return true
	}
	return false
}

func (m *Model) top() *window {
	if len(m.windows) == 0 {
		return nil
	}
	return m.windows[len(m.windows)-1]
}

func (m *Model) close(w *window) {
	m.windows = slices.DeleteFunc(m.windows, func(other *window) bool { return other == w })
}

func (m *Model) unusable() bool {
	return slices.ContainsFunc(m.windows, func(w *window) bool { return w.unusable })
}

func (m *Model) windowKey(w *window, msg tea.KeyPressMsg) tea.Cmd {
	if w.keys != nil {
		if cmd, done := w.keys(msg); done {
			return cmd
		}
	}
	key := msg.String()
	if w.quits() && m.quitKey(key) {
		return nil
	}
	for _, c := range w.choices {
		if c.key != "" && c.key == key {
			return m.choose(w, c)
		}
	}
	if w.focus != noFocus && len(w.choices) > 0 {
		switch key {
		case "enter":
			return m.choose(w, w.choices[w.focus])
		case "tab", "right", "l":
			w.focus = (w.focus + 1) % len(w.choices)
			return nil
		case "shift+tab", "left", "h":
			w.focus = (w.focus + len(w.choices) - 1) % len(w.choices)
			return nil
		}
	}
	p := m.place(w)
	w.pager.key(key, len(p.content), p.shown)
	return nil
}

// quits reports whether the user can end the UI from here, because there is no way back to the table.
func (w *window) quits() bool {
	return slices.ContainsFunc(w.choices, func(c choice) bool { return c.key == quitCommand })
}

func (m *Model) choose(w *window, c choice) tea.Cmd {
	m.close(w)
	m.message = message{}
	return c.do()
}

func act(do func()) func() tea.Cmd { return func() tea.Cmd { do(); return nil } }

func nothing() tea.Cmd { return nil }

// placed is a window with its place on the screen.
type placed struct {
	x, y, width int
	content     []line
	shown       int // lines of the content that fit
	foot        []line
}

const (
	windowMargin = 2 // cells between the border and the text
	windowLeast  = 1 // cells of the table that stay visible on each side
)

// place puts a window into the middle of the table, and over the header only when it needs the room. The
// message below the table stays visible.
func (m *Model) place(w *window) placed {
	p := placed{width: min(w.width, m.width-2*windowLeast)}
	inner := p.width - 2*windowMargin
	p.content = w.lines(inner)
	if w.foot != nil {
		p.foot = w.foot(inner)
	} else {
		p.foot = w.footer(inner)
	}
	room := m.height - messageHeight
	p.shown = min(len(p.content), max(room-2-len(p.foot), 1))
	p.x = (m.width - p.width) / 2
	height := p.shown + len(p.foot) + 2
	if p.y = headerHeight + (room-headerHeight-height)/2; height > room-headerHeight {
		p.y = max(room-height, 0)
	}
	return p
}

// draw puts a window in front of the frame.
func (m *Model) draw(frame []line, w *window) {
	p := m.place(w)
	content, position := w.pager.visible(p.content, p.shown)
	body := make([]line, 0, p.shown+len(p.foot))
	for _, l := range append(slices.Clone(content), p.foot...) {
		body = append(body, append(line{{strings.Repeat(" ", windowMargin-1), plain}}, l.fit(p.width-2*windowMargin)...))
	}
	look, title := w.look, line{{w.title, heading}}
	if look == plain {
		look = front
	}
	for i, l := range box(body, p.width, look, title, position) {
		if p.y+i < len(frame) {
			frame[p.y+i] = frame[p.y+i].fit(m.width).cover(p.x, l)
		}
	}
}

// footer shows the choices as buttons, or as keys.
func (w *window) footer(width int) []line {
	var out line
	for i, c := range w.choices {
		if i > 0 {
			out = append(out, span{"    ", plain})
		}
		switch {
		case w.focus == noFocus:
			out = append(out, span{c.key, shortcut}, span{" " + c.label, quiet})
		case i == w.focus: // brackets, because the colour may be missing
			out = append(out, span{"[ " + c.label + " ]", focused})
		default:
			out = append(out, span{"  " + c.label + "  ", plain})
		}
	}
	if out.width() > width { // one below the other
		var column []line
		for _, c := range w.choices {
			column = append(column, line{{text.Fit(c.key, 6), shortcut}, {c.label, quiet}})
		}
		return append([]line{{}}, column...)
	}
	return []line{{}, centred(out, width)}
}

func centred(l line, width int) line {
	return append(line{{strings.Repeat(" ", max(width-l.width(), 0)/2), plain}}, l...)
}

// pager scrolls lines that are more than what fits.
type pager struct{ offset int }

func (p *pager) key(key string, total, height int) {
	p.offset = min(max(scrolled(key, p.offset, total, height), 0), max(total-height, 0))
}

// visible returns the part of content that fits and, when there is more, which part that is.
func (p *pager) visible(content []line, height int) ([]line, string) {
	if len(content) <= height {
		return content, ""
	}
	// Another height after a resize may leave the offset too far down.
	first := min(p.offset, len(content)-height)
	return content[first : first+height], fmt.Sprintf("%d-%d of %d", first+1, first+height, len(content))
}

// scrolled returns the position after a key, not limited yet.
func scrolled(key string, at, total, height int) int {
	switch key {
	case "up", "k":
		return at - 1
	case "down", "j":
		return at + 1
	case "pgup":
		return at - height
	case "pgdown":
		return at + height
	case "home", "g":
		return 0
	case "end", "G":
		return total
	}
	return at
}
