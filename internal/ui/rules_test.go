// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRulesScreen(t *testing.T) {
	u := newUser(t, threeRules, "")
	u.sees("PF: unknown, r asks", "3 changes not applied", "Rules: 3, 1 disabled", "rules[3]",
		"# NAME STATE DIR ACTION PROTO REMOTE PORTS IFACE",
		"> 1 web enabled out block tcp web.example.com 443, 80 any",
		"2 ssh enabled in pass tcp 192.0.2.0/24 22 en0", "3 ping disabled in block icmp any all any",
		"<A> Apply", "<ctrl-d> Delete", "<3> Anchors")
	u.press("down", "down", "enter")
	u.sees("<ping>", "Place 3 of 3", "Id ping", "State disabled", "Direction in, block", "Remote any", "Ports icmp on any interface", "Log off",
		"Note 日本 Černý", "e edit esc close")
	u.press("e")
	u.sees("<Edit ping>")
	u.press("esc", "up", "d")
	u.sees("<ssh>", "Ports tcp 22 on en0", "Warning: rule ssh: a pass rule is final")
}

func TestToggle(t *testing.T) {
	u := newUser(t, threeRules, "")
	u.press("space")
	u.wantRules("-web ssh -ping")
	u.sees("Rule web is disabled")
	u.press("space")
	u.wantRules("web ssh -ping")
	u.press("down", "space", "space")
	u.sees("Warning: rule ssh: a pass rule is final", "VPN kill switch")
}

func TestReorder(t *testing.T) {
	u := newUser(t, threeRules, threeRules)
	u.sees("Draft: same as confirmed")
	u.press("K") // the first one cannot go up
	u.wantRules("web ssh -ping")
	u.press("J")
	u.wantRules("ssh web -ping")
	u.sees("1 change not applied", "> 2 web")
	u.press("J", "J")
	u.wantRules("ssh -ping web")
	u.press("K", "K")
	u.wantRules("web ssh -ping")
}

func TestDelete(t *testing.T) {
	u := newUser(t, threeRules, "")
	u.press("ctrl+d")
	u.sees("<Delete>", "Delete rule 1 (web) from the draft?", "[ Cancel ]")
	u.press("enter")
	u.wantRules("web ssh -ping")
	u.press("ctrl+d", "esc", "ctrl+d", "x", "y", "tab", "enter")
	u.wantRules("ssh -ping")
	u.press("ctrl+d", "tab", "enter", "ctrl+d", "left", "enter")
	u.wantRules("")
	u.sees("The draft has no rules")
	u.press("ctrl+d", "d", "e", "space", "J", "down") // nothing to act on
	u.wantRules("")
}

func TestListScrolls(t *testing.T) {
	u := newUser(t, manyRules(60), "")
	u.press("end")
	u.sees("> 60 r60", "46-60 of 60")
	u.press("home")
	u.sees("> 1 r1 ", "1-15 of 60")
	for range 30 {
		u.press("down")
	}
	u.sees("31 r31")
	u.press("pgup", "pgup", "pgup", "pgdown")
	u.sees("> 16 r16")
}

func manyRules(n int) string {
	var list []string
	for i := range n {
		list = append(list, fmt.Sprintf(`{"id": "r%d", "direction": "in", "action": "block"}`, i+1))
	}
	return `{"version": 1, "rules": [` + strings.Join(list, ",") + `]}`
}

func TestSaveFails(t *testing.T) {
	u := newUser(t, "", "")
	u.press("a", "web", "tab", "space", "tab", "space", "tab", "tab", "tab", "any")
	u.write("draft", "a file where the directory should be")
	u.press("enter")
	u.sees("<Error>", "The draft was not saved: not a directory")
	u.press("esc")
	u.sees("<Add rule>", "name web") // nothing typed is lost
	if err := os.Remove(u.path("draft")); err != nil {
		t.Fatal(err)
	}
	u.press("enter")
	u.wantRules("web")
}

func TestFilter(t *testing.T) {
	start := func(t *testing.T, filter string) *user {
		u := newUser(t, threeRules, threeRules)
		u.press("/", filter)
		return u
	}
	t.Run("while typing", func(t *testing.T) {
		u := start(t, "in")
		u.sees("/in", "rules[2/3] </in>", "> 2 ssh", "3 ping")
		u.seesNot("web.example.com")
		u.press(" pass")
		u.sees("rules[1/3]")
		u.press("x")
		u.sees("No rule matches the filter", "rules[0/3]")
		u.press("e", "space", "d", "ctrl+u", "enter") // all of that is text, until enter
		u.sees("rules[3]")
		u.wantRules("web ssh -ping")
	})
	t.Run("esc clears it", func(t *testing.T) {
		u := start(t, "ssh")
		u.press("esc")
		u.sees("rules[3]", "> 2 ssh")
		u.press("/", "PING", "enter", "esc")
		u.sees("rules[3]", "> 3 ping")
	})
	t.Run("no rule is left", func(t *testing.T) {
		u := start(t, "nothing like this")
		u.press("enter", "space", "d", "e", "ctrl+d", "J", "down")
		u.sees("No rule matches")
		u.wantRules("web ssh -ping")
	})
	// Every action hits the rule that is shown, not the one with the same number in the whole list.
	t.Run("space", func(t *testing.T) {
		u := start(t, "ssh")
		u.press("enter", "space")
		u.wantRules("web -ssh -ping")
	})
	t.Run("toggled out of the filter", func(t *testing.T) {
		u := start(t, "enabled")
		u.press("enter", "down", "space")
		u.wantRules("web -ssh -ping")
		u.sees("Rule ssh is disabled", "rules[1/3]", "> 1 web")
	})
	t.Run("detail and edit", func(t *testing.T) {
		u := start(t, "p") // http is nowhere, so ssh (tcp, pass) and ping, and web (tcp)
		u.press("ctrl+u", "ping", "enter", "d")
		u.sees("<ping>", "Place 3 of 3")
		u.press("e", "Ping", "enter")
		u.wantRules("web ssh -Ping")
	})
	t.Run("delete", func(t *testing.T) {
		u := start(t, "ssh")
		u.press("enter", "ctrl+d")
		u.sees("Delete rule 2 (ssh)")
		u.press("tab", "enter")
		u.wantRules("web -ping")
	})
	t.Run("move", func(t *testing.T) {
		u := start(t, "ssh")
		u.press("enter", "K")
		u.sees("Warning: rules cannot be moved while a filter", "Press esc to clear")
		u.press("J")
		u.wantRules("web ssh -ping")
		u.press("esc", "K")
		u.wantRules("ssh web -ping")
	})
	t.Run("a new rule is always shown", func(t *testing.T) {
		u := start(t, "ssh")
		u.press("enter", "a", "new", "tab", "space", "tab", "space", "space", "tab", "tab", "tab", "any", "enter")
		u.sees("rules[4]", "> 4 new")
	})
	t.Run("the note counts", func(t *testing.T) {
		u := start(t, "")
		u.send(tea.PasteMsg{Content: "černý\x1b"})
		u.sees("rules[1/3] </černý>", "> 3 ping")
	})
}

func TestCommands(t *testing.T) {
	u := newUser(t, oneRule, "")
	for command, want := range map[string]string{"status": "status", "anchors": "anchors", "rules": "rules[1]", "help": "<Help>"} {
		u.press(":", command, "enter")
		u.sees(want)
		u.press("esc", "1")
	}
	u.press(":", "pods", "enter")
	u.sees("Error: there is no command pods. There are rules, status, anchors")
	u.press(":", "status", "esc")
	u.sees("rules[1]")
	u.press(":", "q", "enter")
	if !u.quit {
		t.Error("still running")
	}
}

func TestColumns(t *testing.T) {
	remotes := `"remote": ["192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "a-long-name.example.com"]`
	draft := `{"version": 1, "rules": [
		{"id": "a", "name": "A name of exactly 60 characters, and that is all one can use", "direction": "out", "action": "block", "protocol": "tcp", ` + remotes + `,
			"ports": ["1", "2", "3", "8000-8010", "9000-9010"], "interface": "utun123456789"},
		{"id": "x", "direction": "in", "action": "pass"}]}`
	t.Run("long values", func(t *testing.T) { longValues(newUser(t, draft, "")) })
	t.Run("no holes", func(t *testing.T) { noHoles(newUser(t, threeRules, "")) })
}

func longValues(u *user) {
	// Nothing is cut in a wide window, and what follows a column does not depend on the width.
	u.resize(230, 50)
	u.sees("A name of exactly 60 characters, and that is all one can use enabled", "2001:db8::/32, a-long-name.example.com 1, 2, 3, 8000-8010, 9000-9010 utun123456789")
	u.resize(minWidth, minHeight)
	u.sees("192.0.2.0/24~", "IFACE")
}

// The ports follow the remote closely, however wide the window is.
func noHoles(u *user) {
	u.resize(200, 50)
	for _, l := range strings.Split(withoutStyle(u.screen()), "\n") {
		if strings.Contains(l, "web.example.com") && !strings.Contains(l, "web.example.com   443, 80") {
			u.Errorf("a hole before the ports: %q", l)
		}
	}
}
