// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jC3rny/pforte/internal/ui/text"
)

// add makes a rule with a name and leaves the form open when that is not possible.
func (u *user) add(name string) {
	u.press("a", name, "down", "space", "down", "space", "down", "down", "down", "any", "enter")
}

func TestGeneratedID(t *testing.T) {
	u := newUser(t, `{"version": 1, "rules": [{"id": "00000001", "direction": "in", "action": "block"}]}`,
		`{"version": 1, "rules": [{"id": "00000002", "direction": "in", "action": "block"}]}`)
	next := byte(0)
	u.m.random = func(raw []byte) (int, error) { // one id after the other, the first ones are taken
		next++
		copy(raw, []byte{0, 0, 0, next})
		return len(raw), nil
	}
	u.add("Same name")
	u.add("Same name")
	if a, b := u.m.set.Rules[1].ID.String(), u.m.set.Rules[2].ID.String(); a != "00000003" || b != "00000004" {
		t.Errorf("ids %s and %s", a, b)
	}
	u.wantRules("00000001 Same name Same name")
	u.press("e")
	u.seesNot("00000004") // it is not there to be changed
	u.press("esc", "ctrl+d")
	u.sees(`Delete rule 3 ("Same name")`)
	u.press("esc", "d")
	u.sees("Id 00000004")
	u.press("esc", "A")
	u.sees(`+ "Same name" (00000003): in pass`, `+ "Same name" (00000004): in pass`, "- 00000002: in block")
}

func TestGeneratedIDIsRandom(t *testing.T) {
	u := newUser(t, "", "")
	u.add("x")
	if id := u.m.set.Rules[0].ID.String(); !regexp.MustCompile("^[0-9a-f]{8}$").MatchString(id) {
		t.Errorf("id %q", id)
	}
}

func TestNameInTheForm(t *testing.T) {
	for title, c := range map[string]struct{ typed, saved, problem string }{
		"60 characters":  {strings.Repeat("ž", 60), strings.Repeat("ž", 60), ""},
		"61 characters":  {strings.Repeat("ž", 61), "", "must have at most 60 characters"},
		"right to left":  {"a\u202egnp.exe", "agnp.exe", ""}, // such characters never get into a field
		"zero width":     {"SSH\u200b", "SSH", ""},
		"no shape":       {"SSH\u3164", "", "must consist of visible characters on one line"},
		"nothing":        {"", "", "is required"},
		"only spaces":    {"   ", "", "is required"},
		"spaces outside": {"  SSH z domu ", "SSH z domu", ""},
	} {
		t.Run(title, func(t *testing.T) {
			u := newUser(t, oneRule, "")
			u.add(c.typed)
			u.wantRules(strings.TrimSpace("web " + c.saved))
			if c.problem != "" {
				u.sees("<Add rule>", "Error: "+c.problem)
			}
		})
	}
}

// The program that wrote the draft may be another one.
func TestDraftWithAHiddenName(t *testing.T) {
	u := newUser(t, strings.Replace(threeRules, `"id": "ssh"`, `"id": "ssh", "name": "a\u202egnp.exe"`, 1), "")
	u.sees("rule 2 (ssh), name: must consist of visible characters on one line")
	if strings.Contains(u.screen(), "\u202e") {
		t.Error("the character is on the screen")
	}
}

func TestRenameInTheUI(t *testing.T) {
	u := newUser(t, threeRules, threeRules)
	u.press("e", "Web servery", "enter", "A")
	u.sees(`~ "Web servery": name "" -> "Web servery"`, "Only names or notes change, and pf gets neither", "it stays as it is", "without a countdown", "Otherwise OK loads the rules as usual")
	u.seesNot("30 seconds", "+ ", "- web")
	u.press("esc", "space", "A")
	u.sees("within 30 seconds")
	u.press("esc", "/", "SERVERY", "enter")
	u.sees("rules[1/3]", "> 1 Web servery")
	u.press("esc", "down", "e", "Dálkový přístup", "enter", "/", "ssh", "enter") // the id is found too
	u.sees("rules[1/3]", "> 2 Dálkový")
}

func TestWideNames(t *testing.T) {
	const wide, combined = "東京のサーバーへの接続", "e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301"
	u := newUser(t, `{"version": 1, "rules": [
		{"id": "a", "name": "`+wide+`", "direction": "in", "action": "block", "protocol": "tcp", "remote": ["192.0.2.0/24", "2001:db8::/32"], "ports": ["22", "8000-8010"], "interface": "en0"},
		{"id": "b", "name": "`+combined+`", "direction": "in", "action": "block", "protocol": "udp"},
		{"id": "c", "name": "Plain", "direction": "in", "action": "block"}]}`, "")
	for _, size := range [][2]int{{minWidth, minHeight}, {200, 50}} {
		u.resize(size[0], size[1])
		column := -1
		for _, l := range strings.Split(withoutStyle(u.screen()), "\n") {
			before, _, found := strings.Cut(l, " enabled ")
			if !found {
				continue
			}
			if at := text.Width(before); column >= 0 && at != column {
				t.Errorf("at %v the state is in column %d and %d", size, column, at)
			} else {
				column = at
			}
			if text.Width(l) != size[0] {
				t.Errorf("a row of %d cells at %v: %q", text.Width(l), size, l)
			}
		}
		if column < 0 {
			t.Errorf("no rows at %v", size)
		}
	}
	u.sees(wide+" ", combined+" ")
	u.resize(minWidth, minHeight)
	u.press("d")
	u.sees("<" + wide + ">")
}

const covered = `{"version": 1, "rules": [
	{"id": "all", "name": "SSH odkudkoli", "direction": "in", "action": "block", "protocol": "tcp", "ports": ["22"]},
	{"id": "home", "name": "SSH z domu", "direction": "in", "action": "pass", "protocol": "tcp", "remote": ["192.0.2.0/24"], "ports": ["22"]}]}`

func TestWarningOfARuleThatNeverApplies(t *testing.T) {
	const never = `rule "SSH z domu" never applies, rule 1 "SSH odkudkoli" above it already covers the same traffic. Move it up with K.`
	u := newUser(t, covered, "")
	u.press("d")
	u.sees("Place 1 of 2")
	u.seesNot("never applies") // where it is, not what is wrong with another one
	u.press("esc", "down", "d")
	u.sees("Warning: " + never)
	u.press("esc", "A")
	u.sees("! " + never)
	u.press("esc", "K")
	u.seesNot("never applies")
	u.sees(`Rule "SSH z domu" is number 1 now`)
	u.wantRules("SSH z domu SSH odkudkoli") // the order is only changed by the user
	u.press("J")
	u.sees("Warning: " + never)
	u.press("space")
	u.sees(`Rule "SSH z domu" is disabled`)
	u.press("space") // the more useful warning wins over the one of every pass rule
	u.sees("Warning: " + never)
	u.press("e", "end", "x", "enter")
	u.sees(`Warning: rule "SSH z domux" never applies`)
	u.press("up", "space", "space") // it concerns the rule below, but this one has caused it
	u.sees(`Warning: rule "SSH z domux" never applies`)
	u.press("e", "tab", "space", "enter") // out
	u.seesNot("never applies")
}

// The rule in the middle is covered and covers another one. What is wrong with itself comes first.
func TestOwnWarningComesFirst(t *testing.T) {
	u := newUser(t, `{"version": 1, "rules": [{"id": "a", "direction": "in", "action": "pass", "protocol": "tcp"},
		{"id": "b", "state": "disabled", "direction": "in", "action": "block", "protocol": "tcp"},
		{"id": "c", "direction": "in", "action": "block", "protocol": "tcp", "ports": ["23"]}]}`, "")
	u.press("down", "space")
	u.sees("Warning: rule b blocks no new connection, rule 1 (a) above it")
}

func TestWarningOfABlockRuleBehindAPassRule(t *testing.T) {
	u := newUser(t, `{"version": 1, "rules": [{"id": "a", "direction": "in", "action": "pass", "protocol": "tcp"},
		{"id": "b", "direction": "in", "action": "block", "protocol": "tcp", "ports": ["23"]}]}`, "")
	u.press("down", "d")
	u.sees("rule b blocks no new connection, rule 1 (a) above it already passes the same traffic. Move it up with K.")
	u.seesNot("never applies")
}
