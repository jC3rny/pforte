// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

const statusJSON = `{"version": 1, "time": "2026-01-02T03:04:05Z", "pf": {"enabled": true, "holds_reference": true, "anchor_point": false},
	"loaded": "different", "has_confirmed": true, "apply_pending": true,
	"last_apply": {"time": "2026-01-02T03:00:00Z", "outcome": "restore_failed", "reason": "gone\u001b[2J"},
	"rules": [{"id": "web", "evaluations": 12, "packets": 3, "bytes": 456}],
	"hosts": [{"name": "web.example.com", "addresses": ["192.0.2.1", "2001:db8::1"], "resolved_at": "2026-01-02T01:04:05Z"}],
	"other_anchors": [{"name": "com.example/\u001b]0;title\u0007", "rules": ["block drop all\u202e\u009b2J", "ANCHOR-RULES"]},
		{"name": "empty", "rules": []}, {"name": "secret", "rules": null, "problem": "not readable"}],
	"problems": ["something\nis wrong"]}`

func TestStatus(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.write("status.json", statusJSON)
	u.helper("cat '" + u.path("status.json") + "'")
	u.resize(minWidth, 45)
	u.press("2")
	u.sees("The state of pf is not known", "PF: unknown")
	if u.calls() != "" {
		t.Fatal("asked without a request of the user")
	}
	u.press("r")
	if u.runs != 1 {
		t.Errorf("handed over %d times, sudo needs the password once", u.runs)
	}
	u.sees("PF: on", "NOT evaluated, the rules of pforte have no effect", "NOT the confirmed rules", "An apply waits",
		"the next apply, boot or refresh rolls it back",
		"restore failed gone?[2J", "Problem: something?is wrong", "web 12 3 456", "web.example.com (2h0m0s old)", "192.0.2.1 2001:db8::1")
	if u.read("args") != "status\n--json\n" {
		t.Errorf("arguments %q", u.read("args"))
	}
	u.write("remembered", "")
	u.press("r")
	if u.runs != 1 {
		t.Error("handed over although sudo remembers the password")
	}
	u.press("3")
	u.sees("anchors[3]", "com.example/?]0;title?", "block drop all??2J", "empty (no rules)", "secret Problem: not readable")
	u.press("esc")
	u.sees("rules[1]")
}

func TestStatusFromTheRules(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.write("status.json", statusJSON)
	u.helper("cat '" + u.path("status.json") + "'")
	u.press("r")
	u.sees("PF: on", "The state of pf is as of", "rules[1]")
}

func TestStatusFails(t *testing.T) {
	for name, c := range map[string]struct {
		script string
		code   int
		want   string
	}{
		"refused":       {"echo 'sudo: 3 incorrect password attempts\x1b[2J' >&2", 1, "sudo: 3 incorrect password attempts?[2J"},
		"cancelled":     {"", 1, "sudo was refused or cancelled"},
		"not JSON":      {"echo hello", 0, "not valid"},
		"other version": {`echo '{"version": 9}'`, 0, "install the matching pfortectl"},
		"too much":      {"head -c 17000000 /dev/zero", 0, "too large"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUser(t, oneRule, "")
			u.helper(c.script + "\nexit " + strconv.Itoa(c.code))
			u.press("2", "r")
			u.sees("<Error>", "could not be read", c.want)
			u.press("esc") // meant for what was there before the window opened
			u.sees("<Error>")
			u.pass(settle)
			u.press("esc")
			u.sees(c.want, "Press r to try again", "PF: unknown")
			u.press("1")
			u.sees("rules[1]")
		})
	}
}

// The answer to r may come when an apply has begun. Then the terminal is not free.
func TestStatusFailsDuringAnApply(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.countdown("") // and no status.json, so status fails
	u.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
	u.send(tea.KeyPressMsg{Code: 'A', Text: "A"})
	u.send(keys["enter"])
	u.sees("Confirm new rules", "the state of pf was not read, because an apply is running")
	if u.runs != 0 {
		t.Error("status took the terminal during an apply")
	}
	u.pass(settle)
	u.press("yes", "enter")
	u.sees("confirmed and active")
	u.settle()
	if u.runs != 0 {
		t.Error("status took the terminal after the apply")
	}
}

// The same when sudo had the terminal before the apply, and its error comes only now.
func TestStatusErrorComesDuringAnApply(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.countdown("")
	u.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
	u.next(patience) // the answer without the terminal, which leads to the handover
	u.send(tea.KeyPressMsg{Code: 'A', Text: "A"})
	u.send(keys["enter"])
	u.sees("Confirm new rules", "because an apply is running")
	u.seesNot("<Error>")
	u.pass(settle)
	u.press("yes", "enter")
	u.sees("confirmed and active")
	u.wantAnswer("yes")
	if u.runs != 1 {
		t.Errorf("handed over %d times", u.runs)
	}
}

// A status that takes longer than a whole apply knows nothing that is still of use.
func TestStatusIsOlderThanAnApply(t *testing.T) {
	for name, end := range map[string]string{"fails": "exit 1", "succeeds": "cat old.json"} {
		t.Run(name, func(t *testing.T) {
			u := newUser(t, oneRule, "")
			u.countdown("")
			u.write("old.json", statusJSON)
			u.write("status.json", strings.Replace(statusJSON, `"enabled": true`, `"enabled": false`, 1))
			// The first status waits, the one after the apply does not.
			u.program("pfortectl", strings.Replace(u.read("pfortectl"), `if [ "$1" = status ]; then`,
				`if [ "$1" = status ] && [ ! -e first ]; then : >first; while [ ! -e go ]; do sleep 0.01; done; `+end+`; exit; fi
if [ "$1" = status ]; then`, 1))
			u.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
			for {
				if _, err := os.Stat(u.path("first")); err == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
			u.send(tea.KeyPressMsg{Code: 'A', Text: "A"})
			u.send(keys["enter"])
			u.sees("Confirm new rules")
			u.pass(settle)
			u.send(tea.KeyPressMsg{Code: 'y', Text: "yes"})
			u.send(keys["enter"])
			u.sees("confirmed and active", "PF: off")
			u.write("go", "")
			u.settle()
			u.sees("confirmed and active", "PF: off")
			u.seesNoWindow()
			if u.runs != 0 {
				t.Error("it took the terminal")
			}
		})
	}
}

// An apply that was stopped before pfortectl got it has changed nothing, so an answer from before it counts.
func TestStatusIsOlderThanAStoppedApply(t *testing.T) {
	for name, c := range map[string]struct {
		end, sees string
		runs      int
	}{
		"succeeds": {"cat status.json", "The state of pf is as of", 0},
		"fails":    {"exit 1", "The state of pf could not be read", 1}, // the second try has the terminal
	} {
		t.Run(name, func(t *testing.T) {
			u := newUser(t, oneRule, "")
			u.write("remembered", "")
			u.write("status.json", statusJSON)
			u.helper("while [ ! -e go ]; do sleep 0.01; done; " + c.end)
			u.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
			u.send(tea.KeyPressMsg{Code: 'A', Text: "A"})
			u.send(keys["enter"])
			u.sees("Asking sudo")
			u.send(keys["esc"])
			u.sees("stopped, nothing was changed")
			u.write("go", "")
			u.settle()
			u.sees(c.sees)
			if u.runs != c.runs {
				t.Errorf("handed over %d times, want %d", u.runs, c.runs)
			}
		})
	}
}

func TestAnchorsScroll(t *testing.T) {
	u := newUser(t, oneRule, "")
	long := strings.Replace(statusJSON, `"ANCHOR-RULES"`, strings.Repeat(`"pass quick all flags S/SA keep state", `, 50)+`"last one"`, 1)
	u.write("status.json", long)
	u.helper("cat '" + u.path("status.json") + "'")
	u.press("3", "r")
	u.sees("1-16 of")
	u.press("G")
	u.sees("secret Problem: not readable")
	u.press("g")
	u.sees("com.example/")
}
