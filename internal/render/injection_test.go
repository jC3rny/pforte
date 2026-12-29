// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package render

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jC3rny/pforte/internal/rules"
)

// The whole language the renderer may produce, one line at a time.
var allowedLine = regexp.MustCompile(`^(` +
	`# Rendered by pforte, changes made here are lost\.|` +
	`table <r_[a-z0-9-]{1,29}> \{ [0-9a-f.:/ ]+ \}|` +
	`(pass|block) (in|out)( log)? quick( on [a-z0-9]{2,15})?( proto (tcp|udp)| inet proto icmp| inet6 proto icmp6)?` +
	` from (any|<r_[a-z0-9-]{1,29}>) to (any|<r_[a-z0-9-]{1,29}>)( port \{ [0-9: ]+ \})? label "[a-z0-9-]{1,29}"` +
	`)$`)

func checkLines(t *testing.T, text []byte) {
	t.Helper()
	body, ok := strings.CutSuffix(string(text), "\n")
	if !ok {
		t.Errorf("no final newline in %q", text)
	}
	for _, line := range strings.Split(body, "\n") {
		if !allowedLine.MatchString(line) {
			t.Errorf("unexpected line %q", line)
		}
	}
}

// The comments that Annotated adds for people.
var comment = regexp.MustCompile(`^# rule \d+ ".*"$`)

var hostile = []string{
	`"`, `x" from any`, "x\npass in quick all", "x\r\n", "$nr", "$if", "<x>", ">", ";", "x;", "`id`", "$(id)", "{ any }",
	"x y", "\t", "\x00", "\x1b[31m", "\x7f", "\u0085", "\u202e", "\u2066x", "\u200b", "\u2028", "\ufeff", "\ufffd",
	"a\\", "#", "!192.0.2.1", "(en0)", "en0:network", "192.0.2.1 any", "caf\u00e9", "\u0430", "\uff11", "../x", "include",
	strings.Repeat("a", 100_000), strings.Repeat("1", 100_000),
}

// draft gives every field of one rule a value; the fields to test are replaced.
func draft(field string, value any) []byte {
	rule := map[string]any{
		"id": "web", "direction": "in", "action": "pass", "state": "enabled", "protocol": "tcp",
		"remote": []string{"192.0.2.1"}, "ports": []string{"443"}, "interface": "en0", "log": "on", "note": "text", "name": "text",
	}
	rule[field] = value
	data, err := json.Marshal(map[string]any{"version": 1, "rules": []any{rule}})
	if err != nil {
		panic(err)
	}
	return data
}

func TestHostileTextNeverReachesPf(t *testing.T) {
	plain, err := rules.Decode(draft("note", "text"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := Ruleset(plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "direction", "action", "state", "protocol", "remote", "ports", "interface", "log", "note", "name"} {
		t.Run(field, func(t *testing.T) {
			for _, text := range hostile {
				values := []any{text}
				if field == "remote" || field == "ports" {
					values = append(values, []string{text})
				}
				for _, value := range values {
					set, err := rules.Decode(draft(field, value))
					switch {
					case err != nil && len(text) > 1 && strings.Contains(err.Error(), text) && text != "include":
						t.Errorf("the error repeats the input %.40q", text)
					case err != nil:
						continue
					case field == "note" || field == "name":
						// Printable text is a valid note or name, but it must not change the output.
						if got, err := Ruleset(set, nil); err != nil || string(got) != string(want) {
							t.Errorf("%s %.40q changed the output: %v\n%s", field, text, err, got)
						}
						checkAnnotated(t, set, nil, want)
					case text == "include" && (field == "id" || field == "remote"):
						// Harmless as a name: it is only ever written as r_include and "include".
					default:
						t.Errorf("%.40q was accepted", text)
					}
				}
			}
		})
	}
}

// checkAnnotated takes the comments out again: nothing else may differ from the text for pf.
func checkAnnotated(t *testing.T, set rules.Set, resolved Addresses, want []byte) {
	t.Helper()
	got, err := Annotated(set, resolved)
	if err != nil {
		t.Fatal(err)
	}
	var kept strings.Builder
	for line := range strings.Lines(string(got)) {
		if !comment.MatchString(strings.TrimSuffix(line, "\n")) {
			kept.WriteString(line)
		}
	}
	if kept.String() != string(want) {
		t.Errorf("not only comments were added:\n%s", got)
	}
}

// sequence is a linear congruential generator (the constants of MMIX): the same seed always gives the
// same drafts, whatever the Go version.
type sequence uint64

func (s *sequence) below(n int) int {
	*s = *s*6364136223846793005 + 1442695040888963407
	return int(*s>>33) % n
}

// Random drafts from good and hostile parts, with fixed seeds: whatever validates must render within
// the allowed language.
func TestRandomDraftsRenderOnlyTheAllowedLanguage(t *testing.T) {
	good := map[string][]string{
		"id":        {"web", "a", "0", "x-", "a2345678901234567890123456789"},
		"direction": {"in", "out"},
		"action":    {"pass", "block"},
		"state":     {"enabled", "disabled"},
		"protocol":  {"any", "tcp", "udp", "icmp"},
		"interface": {"any", "en0", "utun12", "bridge100"},
		"log":       {"on", "off"},
		"note":      {"", "text", `"quoted" $nr; <x>`},
		"name":      {"", "Text", `"quoted" $nr; <x> \`, "日本"},
	}
	entries := map[string][]string{
		"remote": {"192.0.2.1", "192.0.2.0/24", "2001:db8::/32", "2001:DB8::1", "V4.example.com", "dual.example.com"},
		"ports":  {"1", "443", "8000-8010", "65535"},
	}
	const drafts = 20_000
	valid := 0
	for seed := range sequence(4) {
		random := seed
		pick := func(list []string) string {
			if random.below(60) == 0 {
				return hostile[random.below(len(hostile)-2)] // without the two very long ones
			}
			return list[random.below(len(list))]
		}
		for range drafts / 4 {
			rule := map[string]any{}
			for _, field := range slices.Sorted(maps.Keys(good)) {
				rule[field] = pick(good[field])
			}
			for _, field := range []string{"ports", "remote"} {
				if n := random.below(4); n > 0 {
					var values []string
					for range n {
						values = append(values, pick(entries[field]))
					}
					rule[field] = values
				}
			}
			data, err := json.Marshal(map[string]any{"version": 1, "rules": []any{rule}})
			if err != nil {
				t.Fatal(err)
			}
			set, err := rules.Decode(data)
			if err != nil {
				continue
			}
			lookup := Addresses{}
			for _, host := range set.Hosts() {
				lookup[host] = addrs("203.0.113.1", "2001:db8::7", "::ffff:203.0.113.9")
			}
			text, err := Ruleset(set, lookup)
			if err != nil {
				t.Fatalf("valid draft does not render: %v\n%s", err, data)
			}
			valid++
			checkLines(t, text)
			checkAnnotated(t, set, lookup, text)
		}
	}
	if valid < drafts/10 {
		t.Errorf("only %d of %d drafts were valid, the test does not test much", valid, drafts)
	}
}
