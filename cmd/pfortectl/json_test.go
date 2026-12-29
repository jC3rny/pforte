// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/pf/pftest"
)

// events reads what apply --json has printed so far. stderr is in the same buffer, as lines for people.
func (p *process) events() (events []report.Event, rest string) {
	p.m.t.Helper()
	for line := range strings.Lines(p.output()) {
		if !strings.HasPrefix(line, "{") {
			rest += line
			continue
		}
		if e, err := report.DecodeEvent([]byte(line)); err == nil {
			events = append(events, e)
		} else if strings.HasSuffix(line, "\n") {
			p.m.t.Errorf("not an event: %q", line)
		}
	}
	return events, rest
}

func (p *process) event(kind report.EventKind) (found report.Event) {
	p.m.t.Helper()
	p.m.eventually(string(kind), func() bool {
		events, _ := p.events()
		for _, e := range events {
			if e.Kind == kind {
				found = e
			}
		}
		return found.Kind != ""
	})
	return found
}

func TestApplyAsJSON(t *testing.T) {
	for name, c := range map[string]struct {
		before, after string
		hangUp        bool
		code          int
	}{
		"yes":                     {"", "yes\n", false, exitOK},
		"no":                      {"", "no\n", false, exitUnconfirmed},
		"the UI is gone":          {"", "", true, exitUnconfirmed},
		"yes from the UI's past":  {"yes\n", "\n", false, exitUnconfirmed},
		"half a yes before it":    {"ye", "s\n", false, exitUnconfirmed},
		"early keys, then yes":    {"x\nyes", "yes\n", false, exitOK},
		"consent without its end": {"", "yes", true, exitUnconfirmed},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			previous(m)
			release := m.hold("load")
			loads := len(m.calls("load"))
			begin := time.Now()
			p := m.start("apply", m.draft(blockHost), "--json")
			m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
			p.answer(c.before)
			release()
			question := p.event(report.EventQuestion)
			if question.Seconds != 30 || question.Ends.Before(begin.Add(30*time.Second)) || question.Ends.After(time.Now().Add(30*time.Second)) {
				t.Errorf("the question %+v does not fit to a start at %s", question, begin)
			}
			p.answer(c.after)
			if c.hangUp {
				m.must(p.in.Close())
			}
			p.ends(c.code)
			_, rest := p.events()
			if c.code == exitOK && rest != "" || c.code != exitOK && !strings.HasPrefix(rest, "pfortectl: rolled back") {
				t.Errorf("text besides the events: %q", rest)
			}
			if c.code != exitOK {
				m.isPrevious()
			}
		})
	}
}

func TestMessagesAsJSON(t *testing.T) {
	m := newMachine(t)
	p := m.start("apply", m.draft(sshRule), "--json")
	p.event(report.EventQuestion)
	if got := p.event(report.EventMessage).Text; !strings.HasPrefix(got, "Warning: rule ssh: a pass rule is final") {
		t.Errorf("message %q", got)
	}
	p.answer("no\n").ends(exitUnconfirmed)
}

func TestStuckAsJSON(t *testing.T) {
	t.Run("the restore fails", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		p := m.start("apply", m.draft(blockHost), "--json")
		p.event(report.EventQuestion)
		m.plan("load", "fail", "fail", "fail")
		p.answer("no\n").ends(exitStuck, "THE ROLLBACK FAILED")
		want := report.Event{Kind: report.EventStuck, Repair: report.RepairRestore,
			Command: "sudo /sbin/pfctl -a com.apple/900.pforte -f " + m.path("run/pforte/previous.conf")}
		if got := p.event(report.EventStuck); got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("the record is damaged", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		p := m.start("apply", m.draft(blockHost)).asked()
		dog := m.watchdog()
		m.stop(p.cmd.Process.Pid)
		m.kill(dog, syscall.SIGKILL)
		m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
		m.idle()
		m.must(os.WriteFile(m.path("run/pforte/apply.json"), []byte("{"), 0o600))
		p = m.run(exitStuck, []string{"apply", m.draft(sshRule), "--json"}, "THE ROLLBACK FAILED")
		want := report.Event{Kind: report.EventStuck, Repair: report.RepairOff, Command: "sudo " + m.path("usr/local/libexec/pfortectl") + " off"}
		if got := p.event(report.EventStuck); got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
}

// scripts/integration-macos.sh waits for this line, and people read it.
func TestQuestionOnTheCommandLine(t *testing.T) {
	m := newMachine(t)
	text := m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(exitUnconfirmed).output()
	if !strings.HasPrefix(text, "The new rules are active for 30 seconds.\n") && !strings.Contains(text, "\nThe new rules are active for 30 seconds.\n") {
		t.Errorf("no such line in:\n%s", text)
	}
}

// Without the anchor point the rules do nothing, so that comes as something to show first.
func TestNoAnchorPointIsAnAlert(t *testing.T) {
	const words = "Warning: the main pf ruleset does not evaluate com.apple/*"
	m := newMachine(t)
	m.change(func(s *pftest.State) { s.Main = "" })
	p := m.start("apply", m.draft(sshRule), "--json")
	p.event(report.EventQuestion)
	if got := p.event(report.EventAlert).Text; !strings.HasPrefix(got, words) {
		t.Errorf("alert %q", got)
	}
	p.answer("no\n").ends(exitUnconfirmed)
}

// The advice must fit to the rules, also on the command line.
func TestAdviceOnTheCommandLine(t *testing.T) {
	const ssh, outbound = "a second ssh session", "from this machine now"
	for name, c := range map[string]struct{ rule, want, not string }{
		"outbound": {blockHost, outbound, ssh},
		"inbound":  {blockNet, ssh, outbound},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			text := m.start("apply", m.draft(c.rule)).asked().answer("no\n").ends(exitUnconfirmed, "Open a NEW connection", c.want).output()
			if strings.Contains(text, c.not) {
				t.Errorf("the advice is for the other direction:\n%s", text)
			}
		})
	}
}

// An earlier apply was rolled back, so "nothing was changed" would be wrong when this one then fails.
func TestFailureAfterARecovery(t *testing.T) {
	m := newMachine(t)
	previous(m)
	p := m.start("apply", m.draft(blockHost)).asked()
	dog := m.watchdog()
	m.stop(p.cmd.Process.Pid)
	m.kill(dog, syscall.SIGKILL)
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.idle()
	m.Hosts = nil
	m.configure()
	unknown := strings.Replace(blockHost, "a.example.com", "b.example.com", 1)
	text := m.run(exitFailed, []string{"apply", m.draft(unknown)}, "its rules were rolled back", "does not resolve").output()
	if strings.Contains(text, "nothing was changed") {
		t.Errorf("it says that nothing was changed:\n%s", text)
	}
	m.isPrevious()
}
