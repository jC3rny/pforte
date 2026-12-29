// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/ui/text"
)

func TestAddRule(t *testing.T) {
	u := newUser(t, "", "")
	u.sees("The draft has no rules")
	u.press("a", "SSH z domácí ", "sítě ", "tab", "space", "tab", "space", "tab", "tab", "space", "tab", "192.0.2.0/24 2001:db8::1",
		"tab", "ctrl+u", "22,8000-8010", "tab", "ctrl+u", "en0", "tab", "space", "tab", "my note")
	u.sees(`Warning: rule "SSH z domácí sítě": a pass rule is final`)
	u.press("enter")
	u.sees("> 1 SSH z domác~ enabled in pass tcp", `Warning: rule "SSH z domácí sítě": a pass rule is final`)
	u.press("d")
	u.sees("<SSH z domácí sítě>", "Id "+u.m.set.Rules[0].ID.String(), "Remote 192.0.2.0/24, 2001:db8::1", "Ports tcp 22, 8000-8010 on en0", "Log on", "Note my note")
	u.press("esc")
	u.wantRules("SSH z domácí sítě")
	u.press("a", "second", "tab", "space", "tab", "space", "space", "tab", "tab", "tab", "any", "enter")
	u.wantRules("SSH z domácí sítě second")
	u.sees("> 2 second enabled in block any any all any", "ICMPv6 neighbour discovery")
}

func TestEditRule(t *testing.T) {
	u := newUser(t, threeRules, "")
	u.press("down", "e")
	u.sees("<Edit ssh>", "> name (what you call the rule", "direction in", "remote 192.0.2.0/24", "interface en0")
	u.press("xx", "home", "Secure ", "delete", "end", "backspace", "h", "enter")
	u.wantRules("web Secure h -ping")
	u.sees("> 2 Secure h")
	if got := u.m.set.Rules[1].ID.String(); got != "ssh" {
		t.Errorf("the id is %q now", got)
	}
	u.press("e", "ctrl+u", "tab", "tab", "tab", "tab", "tab", "tab", "ctrl+u", "2222", "enter")
	u.wantRules("web ssh -ping") // a rule may go without a name, only a new one may not
}

func TestFormErrors(t *testing.T) {
	// Places in the form.
	const name, protocol, remote, ports, iface, note = 0, 4, 5, 6, 7, 9
	for title, c := range map[string]struct {
		field int
		typed string
		want  string
	}{
		"name is too long":  {name, strings.Repeat("ž", 61), "Error: must have at most 60 characters"},
		"name is blank":     {name, "\u3164", "Error: must consist of visible characters on one line"},
		"remote":            {remote, "192.0.2.300", "Error: entry 1: not a valid IPv4 address"},
		"host bits":         {remote, "192.0.2.1/24", "the network is 192.0.2.0/24"},
		"remote is empty":   {remote, "", `Error: must not be empty, use "any"`},
		"port":              {ports, "70000", "Error: entry 1: must be a port from 1 to 65535"},
		"interface":         {iface, "wifi", "Error: must be an interface name such as en0"},
		"note is too long":  {note, strings.Repeat("x", 201), "Error: must have at most 200 characters"},
		"ports without tcp": {protocol, "space space", "Error: are only possible with protocol tcp or udp"},
	} {
		t.Run(title, func(t *testing.T) {
			u := newUser(t, threeRules, "")
			u.press("e")
			for range c.field {
				u.press("tab")
			}
			if c.field == protocol {
				u.press("space", "space") // tcp, udp, icmp
				u.press("enter")
			} else {
				u.press("ctrl+u", c.typed, " ", "backspace")
			}
			u.sees(c.want)
			u.press("enter")
			u.sees("correct the marked fields", c.want)
			u.wantRules("web ssh -ping")
		})
	}
}

func TestNewRuleHasNoDefaultForWhatMatters(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.press("a", "enter")
	u.sees("direction (choose) Error: must be one of: in, out", "action (choose) Error: must be one of: pass, block",
		"name Error: is required", `remote Error: must not be empty, use "any"`)
	u.wantRules("web")
}

func TestEveryFieldWithErrorFits(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.press("a", strings.Repeat("x", 61), "down", "down", "down", "down", "down", "/", "down", "x", "down", "-", "down", "down")
	u.send(tea.PasteMsg{Content: strings.Repeat("x", 300)})
	u.press("enter")
	if n := strings.Count(u.screen(), "Error:"); n != 8 { // seven fields and the message
		t.Errorf("%d errors:\n%s", n, u.screen())
	}
	u.sees("note")
}

func TestLeaveForm(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.press("e", "esc")
	u.seesNot("<Edit")
	u.press("e", "x", "esc")
	u.sees("lose what you typed")
	u.press("enter") // the button in brackets is the harmless one
	u.sees("name x")
	u.press("esc", "tab", "enter")
	u.seesNot("<Edit", "lose what")
	u.wantRules("web")
}

func TestPaste(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.press("e", "tab", "tab", "tab", "tab", "tab", "ctrl+u")
	u.send(tea.PasteMsg{Content: "192.0.2.1\r\n192.0.2.2\x1b[31m\u202e"})
	u.sees("remote 192.0.2.1 192.0.2.2[31m")
	u.press("backspace", "backspace", "backspace", "backspace", "enter", "d")
	u.sees("Remote 192.0.2.1, 192.0.2.2")
	u.send(tea.PasteMsg{Content: "ignored outside of the form"})
	u.wantRules("web")
}

func TestInputScrolls(t *testing.T) {
	in := newInput(strings.Repeat("日本x", 30))
	for i := len(in.runes); i >= 0; i-- {
		shown, cell := in.view(20)
		if text.Width(shown) > 20 || cell > 19 || cell < 0 {
			t.Fatalf("at %d: %q, cursor in cell %d", i, shown, cell)
		}
		in.key("left")
	}
}

func TestCursor(t *testing.T) {
	u := newUser(t, oneRule, "")
	if u.m.View().Cursor != nil {
		t.Error("a cursor in the list")
	}
	u.press("e", "web")
	cursor := u.m.View().Cursor
	if cursor == nil {
		t.Fatal("no cursor in a text field")
	}
	row := strings.Split(u.screen(), "\n")[cursor.Y]
	if !strings.Contains(row, "> name") || cursor.X != u.m.place(u.m.top()).x+windowMargin+labelWidth+len("web") {
		t.Errorf("cursor at %d in %q", cursor.X, row)
	}
}
