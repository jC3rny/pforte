// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package text

import (
	"slices"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	for name, c := range map[string][2]string{
		"plain":            {"block in on en0", "block in on en0"},
		"letters and wide": {"Černý 日本", "Černý 日本"},
		"escape sequence":  {"a\x1b[2Jb", "a?[2Jb"},
		"title sequence":   {"\x1b]0;x\x07", "?]0;x?"},
		"8-bit CSI":        {"a\u009b2J", "a?2J"},
		"line breaks":      {"a\r\nb", "a??b"},
		"tab":              {"a\tb", "a b"},
		"delete":           {"a\x7f\bb", "a??b"},
		"bidi override":    {"a\u202eb\u2066c\u200fd", "a?b?c?d"},
		"zero width":       {"a\u200bb\ufeff", "a?b?"},
		"line separator":   {"a\u2028b", "a?b"},
		"not UTF-8":        {"a\xffb\x9b", "a\ufffdb\ufffd"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Clean(c[0]); got != c[1] {
				t.Errorf("Clean(%q) = %q, want %q", c[0], got, c[1])
			}
		})
	}
}

func TestTyped(t *testing.T) {
	if got := Typed("192.0.2.1\n192.0.2.2\x1b\u202e"); got != "192.0.2.1 192.0.2.2" {
		t.Errorf("got %q", got)
	}
}

func TestFit(t *testing.T) {
	for _, c := range []struct {
		in    string
		width int
		want  string
	}{
		{"ab", 4, "ab  "},
		{"abcdef", 4, "abc~"},
		{"日本語", 4, "日~ "},
		{"日本", 4, "日本"},
		{"a\x1b", 3, "a? "},
		{"a", 0, ""},
		{"a", -1, ""},
	} {
		if got := Fit(c.in, c.width); got != c.want {
			t.Errorf("Fit(%q, %d) = %q, want %q", c.in, c.width, got, c.want)
		}
	}
}

func TestSlice(t *testing.T) {
	for _, c := range []struct {
		in          string
		first, last int
		want        string
	}{
		{"abcdef", 0, 3, "abc"},
		{"abcdef", 2, 5, "cde"},
		{"日本語", 0, 3, "日 "},
		{"日本語", 1, 6, " 本語"},
		{"日本語", 1, 3, "  "},
		{"日本語", 2, 4, "本"},
		{"ab", 0, 0, ""},
		{"ab", 2, 2, ""},
	} {
		if got := Slice(c.in, c.first, c.last); got != c.want {
			t.Errorf("Slice(%q, %d, %d) = %q, want %q", c.in, c.first, c.last, got, c.want)
		}
	}
}

func TestWrap(t *testing.T) {
	got := Wrap("  one two three\nfour\x1b\n\n"+strings.Repeat("x", 12), 10)
	want := []string{"  one two", "  three", "four?", "", "xxxxxxxxxx", "xx"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, line := range Wrap(strings.Repeat("日本 ", 20), 9) {
		if Width(line) > 9 {
			t.Errorf("%q is too wide", line)
		}
	}
}
