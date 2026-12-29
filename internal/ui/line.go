// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"strings"

	"github.com/jC3rny/pforte/internal/ui/text"
)

// style is the look of a piece of text. No information depends on it: where a colour says something, the
// text says it too. The colours are in colours.go.
type style uint8

const (
	plain style = iota
	strong
	quiet    // less important than its neighbours
	border   // lines around the table
	front    // the same around a window
	alarm    // the same around a window with bad news
	heading  // in the border
	counter  // number in a heading
	logo     // in the header
	label    // name of a value in the header
	shortcut // key
	digit    // key that is a number
	enabled  // rule
	disabled // rule
	selected // enabled rule with the cursor, over the whole row
	dimmed   // the same for a disabled one
	focused  // button or field that gets the next key
	pass     // action
	block    // action, and what is removed
	good
	caution
	bad
)

// span is text of one style, not cleaned yet.
type span struct {
	text  string
	style style
}

// line is one line of the screen.
type line []span

func styled(s style, t string) line { return line{{t, s}} }

func lines(s style, texts ...string) []line {
	out := make([]line, len(texts))
	for i, t := range texts {
		out[i] = styled(s, t)
	}
	return out
}

// wrapped breaks a text into lines of at most width cells.
func wrapped(s style, t string, width int) []line { return lines(s, text.Wrap(t, width)...) }

// fit cuts a line to exactly width cells or fills it up. Only the selected row keeps its look to the end.
func (l line) fit(width int) line {
	out, left := make(line, 0, len(l)+1), width
	for _, s := range l {
		if left == 0 {
			break
		}
		s.text = text.Cut(s.text, left)
		left -= text.Width(s.text)
		out = append(out, s)
	}
	switch filler := strings.Repeat(" ", left); {
	case left == 0:
	case len(out) > 0 && (out[len(out)-1].style == selected || out[len(out)-1].style == dimmed):
		out[len(out)-1].text += filler
	default:
		out = append(out, span{filler, plain})
	}
	return out
}

func (l line) width() int {
	width := 0
	for _, s := range l {
		width += text.Width(text.Clean(s.text))
	}
	return width
}

// cover puts over in front of the line, beginning at cell x. Both have been fitted before.
func (l line) cover(x int, over line) line {
	var out line
	at, end := 0, x+over.width()
	placed := false
	for _, s := range l {
		width := text.Width(s.text)
		if at < x {
			out = append(out, span{text.Slice(s.text, 0, min(width, x-at)), s.style})
		}
		if !placed && at+width >= x {
			out, placed = append(out, over...), true
		}
		if at+width > end {
			out = append(out, span{text.Slice(s.text, max(end-at, 0), width), s.style})
		}
		at += width
	}
	return out
}

// box draws a border around lines and puts the title into its top. note is shown in the bottom border,
// for example which part of a longer content this is.
func box(body []line, width int, look style, title line, note string) []line {
	inner := width - 2
	edge := func(left, right string, content line, from int) line {
		content = append(line{{" ", look}}, append(content, span{" ", look})...)
		used := content.width()
		out := append(line{{left + strings.Repeat("─", from), look}}, content...)
		return append(out, span{strings.Repeat("─", max(inner-from-used, 0)) + right, look})
	}
	top := line{{"┌" + strings.Repeat("─", inner) + "┐", look}}
	if len(title) > 0 {
		if title.width() > inner-4 {
			title = title.fit(inner - 4)
		}
		top = edge("┌", "┐", title, (inner-title.width()-2)/2)
	}
	bottom := line{{"└" + strings.Repeat("─", inner) + "┘", look}}
	if note != "" {
		bottom = edge("└", "┘", line{{note, quiet}}, max(inner-text.Width(note)-4, 0))
	}
	out := []line{top}
	for _, l := range body {
		framed := append(line{{"│", look}}, l.fit(inner)...)
		out = append(out, append(framed, span{"│", look}))
	}
	return append(out, bottom)
}

// render is the only way to the terminal: it cleans every span and cuts to the size of the window.
func render(frame []line, width, height int, looks map[style]string) string {
	frame = frame[:min(len(frame), max(height, 0))]
	out := make([]string, len(frame))
	for i, l := range frame {
		var b strings.Builder
		for _, s := range l.fit(width) {
			shown := text.Clean(s.text)
			if code := looks[s.style]; code != "" && shown != "" {
				shown = "\x1b[" + code + "m" + shown + "\x1b[0m"
			}
			b.WriteString(shown)
		}
		out[i] = b.String()
	}
	return strings.Join(out, "\n")
}
