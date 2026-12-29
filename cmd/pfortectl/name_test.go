// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/pf/pftest"
)

// named gives one of the rules of the other tests a name.
func named(rule, name string) string {
	return strings.Replace(rule, `,"direction"`, fmt.Sprintf(`,"name":%q,"direction"`, name), 1)
}

const onlyLabels = "only names or notes have changed"

// changes counts the calls that touch pf or open connections.
func (m *machine) changes() (n int) {
	for _, op := range []string{"load", "flush", "kill", "enable", "disable"} {
		n += len(m.calls(op))
	}
	return n
}

// A name is for people: pf must not even notice that it has changed.
func TestRename(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockHost, sshRule)
	// The table of a removed rule, that pf keeps while a connection is open, is no reason to load again.
	m.change(func(s *pftest.State) { s.Tables["r_removed"] = []string{"192.0.2.1"} })
	before, changes := m.state(), m.changes()
	for _, draft := range [][]string{
		{named(blockHost, "Web odkudkoli"), sshRule},
		{named(blockHost, "Jiný název"), named(sshRule, "SSH")},
		{named(blockHost, "Jiný název"), strings.Replace(sshRule, "}", `,"note":"n"}`, 1)},
	} {
		p := m.run(exitOK, []string{"apply", m.draft(draft...)}, onlyLabels, "pf stays as it is")
		if strings.Contains(p.output(), "yes") {
			t.Errorf("a question:\n%s", p.output())
		}
	}
	if after := m.state(); after.Rules != before.Rules || fmt.Sprint(after.Tables, after.Tokens) != fmt.Sprint(before.Tables, before.Tokens) {
		t.Errorf("pf changed: %+v", after)
	}
	if n := m.changes(); n != changes {
		t.Errorf("%d calls changed something", n-changes)
	}
	for file, want := range map[string]string{"etc/pforte/rules.json": `"name": "Jiný název"`, "etc/pforte/pforte.conf": `# rule 1 "Jiný název"` + "\n"} {
		if text := m.read(file); !strings.Contains(text, want) || strings.Contains(text, "odkudkoli") {
			t.Errorf("%s lacks %s:\n%s", file, want, text)
		}
	}
	if got := m.lastApply().Outcome; got != runstate.OutcomeConfirmed {
		t.Errorf("last apply: %s", got)
	}
	m.isSettled()
	if s := m.status(); s.Loaded != report.LoadedConfirmed || s.Rules[0].Name != "Jiný název" {
		t.Errorf("status: %+v", s)
	}
	m.run(exitOK, []string{"refresh"})
	m.run(exitOK, []string{"boot"})
	if after := m.state(); after.Rules != before.Rules {
		t.Errorf("loaded after boot: %q", after.Rules)
	}
}

// Whenever it is not certain that pf has these rules already, an apply loads them, asks and can go back.
func TestRenameThatTakesTheUsualWay(t *testing.T) {
	newAddress := func(m *machine) {
		m.Hosts["a.example.com"] = []netip.Addr{netip.MustParseAddr("192.0.2.77")}
		m.configure()
	}
	damage := func(name string) func(*machine) {
		return func(m *machine) { m.must(os.WriteFile(m.path(name), []byte("{"), 0o600)) }
	}
	remove := func(name string) func(*machine) { return func(m *machine) { m.must(os.Remove(m.path(name))) } }
	for name, change := range map[string]func(*machine){
		"switched off":              func(m *machine) { m.run(exitOK, []string{"off"}) },
		"empty anchor":              func(m *machine) { m.change(func(s *pftest.State) { s.Rules, s.Tables = "", nil }) },
		"other rules":               func(m *machine) { m.change(func(s *pftest.State) { s.Rules = netRule }) },
		"another table":             func(m *machine) { m.change(func(s *pftest.State) { s.Tables["r_web"] = []string{"192.0.2.10"} }) },
		"pf is off":                 func(m *machine) { m.change(func(s *pftest.State) { s.Enabled, s.Tokens = false, nil }) },
		"off without its reference": func(m *machine) { m.change(func(s *pftest.State) { s.Enabled = false }) },
		"the reference is gone":     func(m *machine) { m.change(func(s *pftest.State) { s.Tokens = []uint64{42} }) },
		"not evaluated":             func(m *machine) { m.change(func(s *pftest.State) { s.Main = "pass all\n" }) },
		"new address":               newAddress,
		"damaged confirmed rules":   damage("etc/pforte/rules.json"),
		"missing confirmed rules":   remove("etc/pforte/rules.json"),
		"damaged addresses":         damage("etc/pforte/addresses.json"),
		"missing addresses":         remove("etc/pforte/addresses.json"),
		"damaged state":             damage("run/pforte/loaded.json"),
		"missing state":             remove("run/pforte/loaded.json"),
		"another confirmed file": func(m *machine) {
			m.must(os.WriteFile(m.path("etc/pforte/rules.json"), []byte(`{"version":1,"rules":[`+blockHost+`]}`), 0o600))
		},
		"an apply to recover": func(m *machine) {
			p := m.start("apply", m.draft(blockNet)).asked()
			dog := m.watchdog()
			m.stop(p.cmd.Process.Pid) // so that it cannot take over
			m.kill(dog, syscall.SIGKILL)
			m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
			m.idle()
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.confirm(blockHost)
			change(m)
			loads := len(m.calls("load"))
			p := m.start("apply", m.draft(named(blockHost, "Web"))).asked()
			if len(m.calls("load")) == loads || m.state().Rules != webRule {
				t.Errorf("not loaded: %+v", m.state())
			}
			p.answer("yes\n").ends(exitOK, "Confirmed.")
			if strings.Contains(p.output(), onlyLabels) {
				t.Errorf("claims that nothing is loaded:\n%s", p.output())
			}
			if text := m.read("etc/pforte/rules.json"); !strings.Contains(text, `"Web"`) {
				t.Errorf("saved:\n%s", text)
			}
			m.isSettled()
		})
	}
}

// Without a change that is only for people, an apply is what it always was.
func TestApplyOfTheSameRulesLoadsThem(t *testing.T) {
	const off = `{"id":"off","direction":"in","action":"block","state":"disabled"}`
	m := newMachine(t)
	m.confirm(blockHost, off)
	for _, draft := range [][]string{{blockHost, off}, {named(blockHost, "Web"), strings.Replace(off, "in", "out", 1)}} {
		loads := len(m.calls("load"))
		m.start("apply", m.draft(draft...)).asked().answer("yes\n").ends(exitOK)
		if len(m.calls("load")) == loads {
			t.Errorf("not loaded: %s", draft)
		}
	}
}

// The files are replaced like at a confirmation: under the lock, and all or none.
func TestRenameIsSavedLikeAConfirmation(t *testing.T) {
	t.Run("the lock", func(t *testing.T) {
		m := newMachine(t)
		m.confirm(blockNet)
		p := m.start("apply", m.draft(blockHost)).asked()
		m.run(exitFailed, []string{"apply", m.draft(named(blockNet, "Net"))}, "another pfortectl command")
		p.answer("no\n").ends(exitUnconfirmed)
		m.isPrevious()
	})
	t.Run("a failure", func(t *testing.T) {
		m := newMachine(t)
		m.confirm(blockNet)
		before := m.read("etc/pforte/rules.json") + m.read("etc/pforte/addresses.json")
		// The second of the three files cannot replace a directory.
		m.must(os.Remove(m.path("etc/pforte/pforte.conf")))
		m.must(os.Mkdir(m.path("etc/pforte/pforte.conf"), 0o700))
		m.run(exitFailed, []string{"apply", m.draft(named(blockNet, "Net"))}, "pforte.conf")
		if after := m.read("etc/pforte/rules.json") + m.read("etc/pforte/addresses.json"); after != before {
			t.Errorf("changed:\n%s", after)
		}
		m.must(os.Remove(m.path("etc/pforte/pforte.conf")))
		m.run(exitOK, []string{"boot"})
		m.isPrevious()
	})
	t.Run("a new file", func(t *testing.T) { // nothing is written into the old one
		m := newMachine(t)
		m.confirm(blockNet)
		m.must(os.Link(m.path("etc/pforte/rules.json"), m.path("old")))
		before := m.read("old")
		m.run(exitOK, []string{"apply", m.draft(named(blockNet, "Net"))}, onlyLabels)
		if m.read("old") != before {
			t.Error("the old file was written to")
		}
		m.isPrevious()
	})
}

// A rule with another name is still the same rule, so its connections stay open when something else changes.
func TestRenameWithAnotherChange(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockNet)
	kills := len(m.calls("kill"))
	p := m.start("apply", m.draft(named(blockNet, "Síť"), named(sshRule, "SSH"))).asked().answer("yes\n").
		ends(exitOK, `Warning: rule "SSH": a pass rule is final`)
	if strings.Contains(p.output(), onlyLabels) || len(m.calls("kill")) != kills {
		t.Errorf("%d connections were ended:\n%s", len(m.calls("kill"))-kills, p.output())
	}
	// Another id is another rule, whatever its name is.
	m.start("apply", m.draft(strings.Replace(named(blockNet, "Síť"), `"net"`, `"net2"`, 1), named(sshRule, "SSH"))).asked().answer("yes\n").ends(exitOK)
	if len(m.calls("kill")) == kills {
		t.Error("the connections of a new rule stayed open")
	}
}

// pfctl reads its rules from standard input and could be confused by whatever is in a name.
func TestNoNameReachesPF(t *testing.T) {
	m := newMachine(t)
	m.confirm(named(blockHost, `Nájezd "x" \ pass all`), named(blockNet, "Nájezd"))
	calls, err := m.pf.Calls()
	m.must(err)
	if len(calls) == 0 {
		t.Fatal("no calls")
	}
	if text := fmt.Sprintf("%+v %+v", calls, m.state()); strings.Contains(text, "jezd") {
		t.Errorf("a name is in %s", text)
	}
	if text := m.read("run/pforte/loaded.json"); text == "" {
		t.Error("nothing is recorded as loaded")
	}
}

func TestCheckNamesTheRules(t *testing.T) {
	m := newMachine(t)
	const wide = `{"id":"all","name":"Vše","direction":"in","action":"block","protocol":"tcp"}`
	p := m.run(exitOK, []string{"check", m.draft(named(blockNet, "Síť"), wide, named(sshRule, "SSH z domácí sítě"))},
		`# rule 1 "Síť"`+"\n", `# rule 3 "SSH z domácí sítě"`+"\n",
		`Warning: rule "SSH z domácí sítě" never applies, rule 2 "Vše" above it already covers the same traffic`)
	if strings.Contains(p.output(), "with K") {
		t.Errorf("a hint about a key of the UI:\n%s", p.output())
	}
	m.run(exitFailed, []string{"check", m.draft(named(blockNet, "a\u202eb"))}, "rule 1 (net), name: must consist of visible characters on one line")
	m.run(exitFailed, []string{"apply", m.draft(named(blockNet, strings.Repeat("ž", 61)))}, "name: must have at most 60 characters")
}
