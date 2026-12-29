// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

const changedRules = `{"version": 1, "rules": [
	{"id": "ping", "direction": "in", "action": "block", "protocol": "icmp"},
	{"id": "ssh", "direction": "in", "action": "pass", "protocol": "tcp", "remote": ["192.0.2.0/24"], "ports": ["22"], "interface": "en0"},
	{"id": "dns", "direction": "out", "action": "pass", "protocol": "udp", "remote": ["192.0.2.53"], "ports": ["53"], "log": "on", "note": "resolver"}]}`

func TestDifference(t *testing.T) {
	u := newUser(t, changedRules, threeRules)
	u.sees("Draft: 4 changes not applied")
	u.press("A")
	u.sees("<Apply>", "+ dns: out pass udp to 192.0.2.53 ports 53 (log) - resolver",
		"- web: out block tcp to web.example.com ports 443, 80",
		"~ ping: state disabled -> enabled", `~ ping: note "日本 Černý" -> ""`,
		"> ssh: now after ping, number 2 (was number 2)",
		"! rule ping: it also blocks ICMPv6", "! rule ssh: a pass rule is final", "[ OK ] Cancel")
	u.press("end")
	u.sees("only if you confirm them within 30 seconds", "[ OK ] Cancel")
	u.press("tab")
	u.sees("OK [ Cancel ]")
	u.press("enter")
	u.seesNot("<Apply>")
	u.press("A", "esc")
	u.seesNot("<Apply>")
	if u.calls() != "" {
		t.Errorf("sudo was called: %s", u.calls())
	}
}

func TestLongDifferenceScrolls(t *testing.T) {
	u := newUser(t, manyRules(60), "")
	u.press("A")
	u.sees("1-18 of", "+ r1:", "[ OK ] Cancel")
	u.press("end")
	u.sees("within 30 seconds", "[ OK ] Cancel")
}

func TestNoDifference(t *testing.T) {
	u := newUser(t, oneRule, oneRule)
	u.press("A")
	u.sees("No difference")
}

func TestHelperIsMissing(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.press("A", "enter")
	u.sees("<Error>", "pfortectl is not installed", "sudo ./pfortectl install")
	u.press("esc", "2", "r")
	u.sees("pfortectl is not installed", "sudo ./pfortectl install")
	u.pass(settle)
	u.press("esc", "1", "space") // the UI goes on
	u.wantRules("-web")
	if u.calls() != "" {
		t.Errorf("sudo was called: %s", u.calls())
	}
}

// The helper of an older version has no --json. That must be clear before anything happens.
func TestOlderHelper(t *testing.T) {
	const mismatch = "this pfortectl does not match pforte"
	t.Run("its help says so", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.program("pfortectl", `echo "  pfortectl apply <draft> [--sha256 <hex>]"; echo "  pfortectl status [--json]"`)
		u.press("A", "enter")
		u.sees("Nothing was changed", mismatch, "./pfortectl install")
		if u.calls() != "" {
			t.Errorf("sudo was called: %s", u.calls())
		}
	})
	t.Run("it does not know names", func(t *testing.T) { // it would refuse the draft as one with an unknown field
		u := newUser(t, oneRule, "")
		u.program("pfortectl", `echo "  pfortectl apply <draft> [--sha256 <hex>] [--json]"; echo "  pfortectl status [--json]"`)
		u.press("A", "enter")
		u.sees("Nothing was changed", mismatch, "./pfortectl install")
		u.press("esc", "A")
		u.program("pfortectl", `echo "  pfortectl apply <draft> [--json]"; echo "`+strings.Replace(fieldsLine(), " name", "", 1)+`"`)
		u.press("enter")
		u.sees("Nothing was changed", mismatch, "./pfortectl install")
		if u.calls() != "" {
			t.Errorf("sudo was called: %s", u.calls())
		}
	})
	t.Run("it refuses the option", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.write("remembered", "")
		u.helper(`echo "pfortectl: usage: pfortectl apply <draft> [--sha256 <hex>]" >&2; exit 2`)
		u.press("A", "enter")
		u.sees("<Apply failed>", "Nothing was changed", mismatch)
	})
}

func TestApplyPassesWhatWasReviewed(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.write("remembered", "")
	u.helper("exit 0")
	u.press("A", "enter")
	u.sees("confirmed and active")
	sum := sha256.Sum256([]byte(oneRule))
	path, err := u.m.draft.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if want := "apply\n" + path + "\n--sha256\n" + hex.EncodeToString(sum[:]) + "\n--json\n"; !strings.Contains(u.calls(),
		"-n "+u.path("pfortectl")+" "+strings.ReplaceAll(strings.TrimSpace(want), "\n", " ")+"\n") {
		t.Errorf("sudo got %q, want %q", u.calls(), want)
	}
}

func TestConfirmedRulesAreReadAgainAfterApply(t *testing.T) {
	u := newUser(t, oneRule, threeRules)
	u.write("remembered", "")
	u.helper("cp \"$2\" '" + u.path("confirmed.json") + "'")
	u.press("A", "enter")
	u.sees("Draft: same as confirmed")
}

func TestDraftChangesBeforeApply(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.write("remembered", "")
	u.helper("exit 0")
	u.press("A")
	u.write("draft/rules.json", threeRules)
	u.press("enter")
	u.sees("Warning: another program has changed the draft", "+ ssh", "OK [ Cancel ]")
	u.press("enter", "tab", "enter") // meant for the window before
	u.sees("+ ssh", "OK [ Cancel ]")
	u.pass(settle)
	u.press("enter")
	u.seesNoWindow()
	if u.calls() != "" {
		t.Fatal("applied a draft that the user has not seen")
	}
	u.press("A", "enter")
	u.sees("confirmed and active")
	u.press("A")
	u.write("draft/rules.json", "{")
	u.press("enter")
	u.sees("The draft cannot be used")
}

func TestApplyThroughLink(t *testing.T) {
	u := newUser(t, "", "")
	u.write("dotfiles/pforte.json", oneRule)
	u.write("draft/x", "")
	if err := os.Symlink("../dotfiles/pforte.json", u.path("draft/rules.json")); err != nil {
		t.Fatal(err)
	}
	u.restart()
	u.write("remembered", "")
	u.helper("exit 0")
	u.press("A", "enter")
	u.sees("confirmed and active")
	if !strings.Contains(u.calls(), "/dotfiles/pforte.json --sha256") {
		t.Errorf("sudo got %q", u.calls())
	}
}
