// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/ui/text"
)

// maxInput is enough for the longest list of host names that a rule may have.
const maxInput = 1 << 16

// input is a line of text with a cursor.
type input struct {
	runes []rune
	at    int // the cursor is before this rune
}

func newInput(s string) input {
	runes := []rune(s)
	return input{runes, len(runes)}
}

func (in *input) String() string { return string(in.runes) }

// insert adds typed or pasted text at the cursor.
func (in *input) insert(s string) {
	added := []rune(text.Typed(s))
	added = added[:min(len(added), maxInput-len(in.runes))]
	in.runes = slices.Insert(in.runes, in.at, added...)
	in.at += len(added)
}

// press takes a typed character or a key that moves the cursor or deletes.
func (in *input) press(msg tea.KeyPressMsg) {
	if msg.Text != "" {
		in.insert(msg.Text)
	} else {
		in.key(msg.String())
	}
}

func (in *input) key(key string) {
	switch key {
	case "left", "ctrl+b":
		in.at = max(in.at-1, 0)
	case "right", "ctrl+f":
		in.at = min(in.at+1, len(in.runes))
	case "home", "ctrl+a":
		in.at = 0
	case "end", "ctrl+e":
		in.at = len(in.runes)
	case "backspace", "ctrl+h":
		if in.at > 0 {
			in.at--
			in.runes = slices.Delete(in.runes, in.at, in.at+1)
		}
	case "delete", "ctrl+d":
		if in.at < len(in.runes) {
			in.runes = slices.Delete(in.runes, in.at, in.at+1)
		}
	case "ctrl+u":
		in.runes, in.at = slices.Delete(in.runes, 0, in.at), 0
	case "ctrl+k":
		in.runes = in.runes[:in.at]
	}
}

// view returns the part around the cursor that fits into width cells, and the cell of the cursor. A "~"
// marks a side on which more text is hidden.
func (in *input) view(width int) (string, int) {
	start, used := in.at, 0
	for start > 0 {
		w := text.Width(string(in.runes[start-1]))
		if used+w > width-2 { // one cell for the cursor, one for the mark
			break
		}
		start--
		used += w
	}
	before := string(in.runes[start:in.at])
	if start > 0 {
		before = "~" + before
	}
	return text.Cut(before+string(in.runes[in.at:]), width), text.Width(before)
}
