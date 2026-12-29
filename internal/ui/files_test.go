// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"os"
	"testing"
)

func TestFirstStart(t *testing.T) {
	t.Run("from the confirmed rules", func(t *testing.T) {
		u := newUser(t, "", threeRules)
		u.sees("There is no draft yet", "have 3 rules", "Draft: not loaded")
		u.press("c")
		u.wantRules("web ssh -ping")
		u.sees("Draft: same as confirmed")
	})
	t.Run("empty", func(t *testing.T) {
		u := newUser(t, "", threeRules)
		u.press("x", "n")
		u.wantRules("")
		u.sees("3 changes not applied")
	})
	t.Run("nothing confirmed", func(t *testing.T) {
		u := newUser(t, "", "")
		u.sees("The draft has no rules")
		if _, err := os.Stat(u.path("draft")); err == nil {
			t.Error("the directory was made before there was anything to save")
		}
		u.press("A")
		u.sees("<Error>", "There is no draft yet")
	})
}

func TestBrokenDraft(t *testing.T) {
	broken := `{"version": 1, "rules": [{"id": "BAD", "direction": "in", "action": "pass"}], "x": 1}`
	u := newUser(t, broken, threeRules)
	u.sees("The draft cannot be used", "rule 1, id: must consist of", "unknown field on line 1", "Draft: not loaded")
	u.press("a", "space", "A", "esc", "enter", "2") // none of these gets past the question
	u.sees("The draft cannot be used")
	u.press("r")
	u.sees("The draft cannot be used")
	if u.read("draft/rules.json") != broken {
		t.Fatal("the broken draft was changed")
	}
	u.press("n")
	u.sees("rules.json.bak.1")
	u.wantRules("")
	if u.read("draft/rules.json.bak.1") != broken {
		t.Error("the backup is not the old file")
	}
}

func TestBrokenDraftCorrected(t *testing.T) {
	u := newUser(t, "{", "")
	u.write("draft/rules.json", oneRule)
	u.press("r")
	u.sees("rules[1]", "> 1 web enabled")
}

func TestConcurrentChange(t *testing.T) {
	start := func(t *testing.T) *user {
		u := newUser(t, threeRules, "")
		u.write("draft/rules.json", oneRule)
		u.press("space")
		u.sees("Another program has changed the draft")
		if u.read("draft/rules.json") != oneRule {
			t.Fatal("the file of the other program was overwritten")
		}
		return u
	}
	t.Run("read theirs", func(t *testing.T) {
		u := start(t)
		u.press("r")
		u.sees("rules[1]", "> 1 web enabled")
	})
	t.Run("keep mine", func(t *testing.T) {
		u := start(t)
		u.press("o")
		u.wantRules("-web ssh -ping")
		if u.read("draft/rules.json.bak.1") != oneRule {
			t.Error("the other version is lost")
		}
	})
	t.Run("deleted", func(t *testing.T) {
		u := newUser(t, threeRules, "")
		if err := os.Remove(u.path("draft/rules.json")); err != nil {
			t.Fatal(err)
		}
		u.press("A")
		u.sees("<Error>", "The draft file is gone")
		u.press("esc", "space")
		u.wantRules("-web ssh -ping")
	})
}

func TestConfirmedCannotBeRead(t *testing.T) {
	u := newUser(t, oneRule, "{")
	u.sees("Draft: confirmed rules unreadable")
	u.press("A")
	u.sees("Error: the confirmed rules in", "every rule counts as added", "+ web")
}
