// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package text makes text from files and commands safe for a terminal and fits it into cells.
package text

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Clean replaces everything that could control the terminal or reorder text: control characters
// (escape sequences start with one), line breaks, bidirectional overrides and other invisible
// characters. A tab becomes a space. The result is one line.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsPrint(r):
			return r
		default:
			return '?'
		}
	}, s)
}

// Typed is Clean for input: a pasted list may have one entry per line, and what cannot be typed is
// left out instead of replaced.
func Typed(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsPrint(r):
			return r
		default:
			return -1
		}
	}, s)
}

// Width is the number of cells that s takes. Wide characters take two.
func Width(s string) int { return ansi.StringWidth(s) }

// Cut cleans s and shortens it to at most width cells. A shortened text ends with "~".
func Cut(s string, width int) string { return ansi.Truncate(Clean(s), max(width, 0), "~") }

// Fit is Cut, filled up with spaces to exactly width cells.
func Fit(s string, width int) string {
	s = Cut(s, width)
	return s + strings.Repeat(" ", max(width-Width(s), 0))
}

// Slice returns the cells from first to last (exclusive) of a clean text. Half of a wide character
// becomes a space, so the result always has last-first cells when s has that many.
func Slice(s string, first, last int) string {
	s = ansi.Truncate(s, last, "")
	s += strings.Repeat(" ", max(last-Width(s), 0))
	rest := ansi.TruncateLeft(s, first, "")
	if Width(rest) > last-first { // a wide character begins before first
		rest = ansi.TruncateLeft(s, first+1, "")
	}
	return strings.Repeat(" ", max(last-first-Width(rest), 0)) + rest
}

// Wrap cleans s and breaks it into lines of at most width cells. Line breaks in s are kept, and the
// indentation of a line is repeated on the lines that continue it.
func Wrap(s string, width int) []string {
	var lines []string
	for line := range strings.SplitSeq(s, "\n") {
		line = Clean(line)
		content := strings.TrimLeft(line, " ")
		indent := line[:len(line)-len(content)]
		if len(indent) >= width {
			indent = ""
		}
		for part := range strings.SplitSeq(ansi.Wrap(content, width-len(indent), " "), "\n") {
			lines = append(lines, strings.TrimRight(indent+part, " "))
		}
	}
	return lines
}
