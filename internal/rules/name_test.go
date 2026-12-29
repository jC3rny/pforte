// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"strings"
	"testing"
)

func TestParseName(t *testing.T) {
	for _, good := range []string{"", "x", "SSH z domácí sítě", "日本 (dům) #1", `"quoted" \\`, "a3f91c07", "🏠 home", "e\u0301",
		strings.Repeat("ž", 60)} {
		if name, err := ParseName(good); err != nil || name.String() != good {
			t.Errorf("%q: got %q, %v", good, name, err)
		}
	}
	for bad, want := range map[string]string{
		strings.Repeat("ž", 61): "at most 60 characters",
		"x\ny":                  "visible", "x\r": "visible", "\t": "visible", "\x00": "visible", "\x1b[2J": "visible", "\x7f": "visible",
		"\u0085": "visible", "\u2028": "visible", // line breaks of Unicode
		"a\u202eb": "visible", "a\u2066b": "visible", "a\u200fb": "visible", "\u061c": "visible", // bidirectional
		"a\u200bb": "visible", "a\u200db": "visible", "\ufeff": "visible", "a\u00adb": "visible", // no width
		"a\u00a0b": "visible", "a\u3000b": "visible", // spaces that look like others
		"\u3164": "visible", "\u115f": "visible", "\uffa0": "visible", "\u2800": "visible", // letters without a shape
		"a\u034fb": "visible", "a\ufe0f": "visible", "a\U000e0061": "visible", // marks and tags without one
		"\ufffd": "visible", "\xff": "visible",
		" ": "space", " x": "space", "x ": "space",
		"\u0301x": "combining",
	} {
		if name, err := ParseName(bad); err == nil || !strings.Contains(err.Error(), want) || name != (Name{}) {
			t.Errorf("%q: got %q, %v", bad, name, err)
		}
	}
}

func TestLabels(t *testing.T) {
	s := mustDecode(t, file(rule("a", `, "name": "SSH"`), rule("b", `, "name": "SSH"`), rule("c", `, "name": "a \"b\""`), rule("ssh", "")))
	for i, want := range []struct{ title, label, numbered string }{
		{"SSH", `"SSH" (a)`, `rule 1 "SSH" (a)`},
		{"SSH", `"SSH" (b)`, `rule 2 "SSH" (b)`},
		{`a "b"`, `"a \"b\""`, `rule 3 "a \"b\""`},
		{"ssh", "ssh", "rule 4 (ssh)"},
	} {
		if r := s.Rules[i]; r.Title() != want.title || s.Label(r) != want.label || s.numbered(i) != want.numbered {
			t.Errorf("rule %d: %s, %s, %s", i+1, r.Title(), s.Label(r), s.numbered(i))
		}
	}
}

func TestOnlyLabels(t *testing.T) {
	before := mustDecode(t, file(rule("a", ""), rule("b", `, "name": "B", "note": "n"`)))
	for name, c := range map[string]struct {
		after []string
		want  bool
	}{
		"same":           {[]string{rule("a", ""), rule("b", `, "name": "B", "note": "n"`)}, false},
		"named":          {[]string{rule("a", `, "name": "A"`), rule("b", `, "name": "B", "note": "n"`)}, true},
		"name and note":  {[]string{rule("a", ""), rule("b", `, "note": "m"`)}, true},
		"also the log":   {[]string{rule("a", ""), rule("b", `, "name": "C", "note": "n", "log": "on"`)}, false},
		"also the order": {[]string{rule("b", `, "name": "C", "note": "n"`), rule("a", "")}, false},
		"also a new one": {[]string{rule("a", `, "name": "A"`), rule("b", `, "name": "B", "note": "n"`), rule("c", "")}, false},
		"one less":       {[]string{rule("a", `, "name": "A"`)}, false},
		"another id":     {[]string{rule("a", ""), rule("c", `, "name": "B", "note": "n"`)}, false},
	} {
		if got := Diff(before, mustDecode(t, file(c.after...))).OnlyLabels(); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
