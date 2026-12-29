// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/pf/pftest"
)

const (
	netRule = `block drop in quick from <r_net> to any label "net"` + "\n"
	webRule = `block drop out quick from any to <r_web> label "web"` + "\n"
)

// previous confirms the rule blockNet, so that a rollback has rules and a table to bring back.
func previous(m *machine) {
	m.t.Helper()
	m.confirm(blockNet)
	m.isPrevious()
}

func (m *machine) isPrevious() {
	m.t.Helper()
	s := m.state()
	if s.Rules != netRule || len(s.Tables) != 1 || !slices.Equal(s.Tables["r_net"], []string{"198.51.100.0/24"}) {
		m.t.Errorf("the previous rules are not back: %q %v", s.Rules, s.Tables)
	}
	if !s.Enabled || len(s.Tokens) != 1 {
		m.t.Errorf("pf enabled %v with %d references", s.Enabled, len(s.Tokens))
	}
	if text := m.read("etc/pforte/rules.json"); !strings.Contains(text, `"net"`) || strings.Contains(text, `"web"`) {
		m.t.Errorf("the confirmed rules changed:\n%s", text)
	}
	if text := m.read("etc/pforte/pforte.conf"); !strings.Contains(text, "r_net") || strings.Contains(text, "r_web") {
		m.t.Errorf("pforte.conf does not belong to rules.json:\n%s", text)
	}
	m.isSettled()
}

// isEmpty checks a Mac on which pforte has left nothing in pf.
func (m *machine) isEmpty() {
	m.t.Helper()
	if s := m.state(); s.Rules != "" || len(s.Tables) != 0 || s.Enabled || len(s.Tokens) != 0 {
		m.t.Errorf("pf is not as before: %+v", s)
	}
	if m.exists("etc/pforte/rules.json") {
		m.t.Error("unconfirmed rules were saved")
	}
	m.isSettled()
}

func (m *machine) isSettled() {
	m.t.Helper()
	for _, name := range []string{"run/pforte/apply.json", "run/pforte/previous.conf"} {
		if m.exists(name) {
			m.t.Errorf("%s is left", name)
		}
	}
	for _, dir := range []string{"run/pforte", "etc/pforte"} {
		entries, _ := os.ReadDir(m.path(dir))
		for _, entry := range entries {
			if strings.Contains(entry.Name(), ".tmp.") {
				m.t.Errorf("%s/%s is left", dir, entry.Name())
			}
		}
	}
}

func (m *machine) lastApply() runstate.Result {
	m.t.Helper()
	result, err := runstate.Peek(m.host).Result()
	m.must(err)
	return result
}

func TestApplyConfirmed(t *testing.T) {
	m := newMachine(t)
	p := m.start("apply", m.draft(blockHost, sshRule)).asked()
	if m.exists("etc/pforte/rules.json") {
		t.Error("saved before the confirmation")
	}
	p.answer("yes\n").ends(exitOK, "Open a NEW connection to this machine now", "and a NEW one from it", "Confirmed.", "Warning: rule ssh: a pass rule is final")
	s := m.state()
	if !strings.HasPrefix(s.Rules, webRule) || !slices.Equal(s.Tables["r_web"], []string{"192.0.2.10", "2001:db8::10"}) {
		t.Errorf("loaded: %+v", s)
	}
	if !s.Enabled || len(s.Tokens) != 1 {
		t.Errorf("pf enabled %v with %d references", s.Enabled, len(s.Tokens))
	}
	for name, mode := range map[string]os.FileMode{
		"etc/pforte": 0o755, "etc/pforte/rules.json": 0o644, "etc/pforte/addresses.json": 0o644,
		"etc/pforte/pforte.conf": 0o644, "run/pforte": 0o700, "run/pforte/token": 0o600, "run/pforte/loaded.json": 0o600,
	} {
		info, err := os.Lstat(m.path(name))
		m.must(err)
		if info.Mode().Perm() != mode {
			t.Errorf("%s has mode %o, want %o", name, info.Mode().Perm(), mode)
		}
	}
	if got := m.lastApply().Outcome; got != runstate.OutcomeConfirmed {
		t.Errorf("last apply: %s", got)
	}
	m.isSettled()

	m.confirm(blockNet)
	if n := len(m.state().Tokens); n != 1 {
		t.Errorf("%d references after the second apply", n)
	}
	m.isPrevious()
}

func TestApplyWithoutConfirmation(t *testing.T) {
	for name, answer := range map[string]string{
		"no": "no\n", "end of input": "", "garbage": "\x00\xffxyz\n", "yes without Enter": "yes",
		"empty line": "\n", "more than yes": "yes please\n", "very long": strings.Repeat("y", 5000) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			previous(m)
			p := m.start("apply", m.draft(blockHost)).asked().answer(answer)
			m.must(p.in.Close())
			p.ends(exitUnconfirmed, "rolled back, the previous rules are active again")
			m.isPrevious()
		})
	}
}

func TestApplyExpires(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.Countdown = 3 * time.Second
	m.configure()
	m.start("apply", m.draft(blockHost)).ends(exitUnconfirmed, "no confirmation within 3s")
	m.isPrevious()
	if got := m.lastApply(); got.Outcome != runstate.OutcomeRolledBack || !strings.Contains(got.Reason, "no confirmation") {
		t.Errorf("last apply: %+v", got)
	}
}

// Stands for a machine that falls asleep while pfctl works.
func TestLoadLongerThanTheCountdown(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.Countdown = 100 * time.Millisecond
	m.configure()
	m.plan("load", "slow")
	p := m.start("apply", m.draft(blockHost)).ends(exitUnconfirmed, "loading took longer")
	if strings.Contains(p.output(), "NEW connection") {
		t.Error("the question was asked although the time was up")
	}
	m.isPrevious()
}

func TestRollbackToAnEmptyAnchor(t *testing.T) {
	m := newMachine(t)
	m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(exitUnconfirmed)
	m.isEmpty()
}

// The anchor and not the file is what comes back: here the confirmed rules were switched off.
func TestRollbackRestoresTheLiveState(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.run(exitOK, []string{"off"})
	m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(exitUnconfirmed)
	if s := m.state(); s.Rules != "" || s.Enabled {
		t.Errorf("not switched off: %+v", s)
	}
}

func TestRollbackKeepsPFEnabledForOthers(t *testing.T) {
	t.Run("with a reference", func(t *testing.T) {
		m := newMachine(t)
		m.change(func(s *pftest.State) { s.Enabled, s.Tokens = true, []uint64{42} })
		m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(exitUnconfirmed)
		if s := m.state(); !s.Enabled || !slices.Equal(s.Tokens, []uint64{42}) {
			t.Errorf("references: %+v", s)
		}
	})
	t.Run("without a reference", func(t *testing.T) {
		m := newMachine(t)
		m.change(func(s *pftest.State) { s.Enabled = true })
		m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(exitUnconfirmed, "keeps its reference")
		if s := m.state(); !s.Enabled || s.Rules != "" {
			t.Errorf("pf is off: %+v", s)
		}
	})
}

// After pfctl -d the stored token is worthless. It must neither count as held nor pile up.
func TestStaleTokenIsReplaced(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.change(func(s *pftest.State) { s.Enabled, s.Tokens = false, nil })
	m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(exitUnconfirmed)
	if s := m.state(); s.Enabled || len(s.Tokens) != 0 {
		t.Errorf("pf was disabled before: %+v", s)
	}
	m.confirm(blockHost)
	if s := m.state(); !s.Enabled || len(s.Tokens) != 1 {
		t.Errorf("references: %+v", s)
	}
}

func TestSecondCommandIsRefused(t *testing.T) {
	m := newMachine(t)
	p := m.start("apply", m.draft(blockHost)).asked()
	for _, args := range [][]string{{"apply", m.draft(blockHost)}, {"boot"}, {"off"}, {"refresh"}, {"uninstall", "--yes"}, {"install", "--yes"}} {
		m.run(exitFailed, args, "another pfortectl command")
	}
	p.answer("yes\n").ends(exitOK)
	m.confirm(blockNet)
}

func TestApplyFailures(t *testing.T) {
	for name, c := range map[string]struct {
		op   string
		plan []string
		code int
		want string
	}{
		"check fails":               {"check", []string{"fail"}, exitFailed, "pf does not accept the rules"},
		"previous rules do not fit": {"check", []string{"ok", "fail"}, exitFailed, `run "pfortectl off" first`},
		"snapshot fails":            {"rules", []string{"fail"}, exitFailed, "cannot read the loaded rules"},
		"load fails":                {"load", []string{"fail"}, exitUnconfirmed, "loading failed"},
		"load has no effect":        {"load", []string{"void"}, exitUnconfirmed, "does not show the rules that were just loaded"},
		"load reports a failure":    {"load", []string{"lost"}, exitUnconfirmed, "loading failed"},
		"load hangs":                {"load", []string{"hang"}, exitUnconfirmed, "no answer within"},
		"restore fails once":        {"load", []string{"fail", "fail"}, exitUnconfirmed, "loading failed"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			previous(m)
			m.Timeout = 3 * time.Second
			m.configure()
			m.plan(c.op, c.plan...)
			m.start("apply", m.draft(blockHost)).ends(c.code, c.want)
			m.isPrevious()
		})
	}
}

func TestEnableFails(t *testing.T) {
	m := newMachine(t)
	m.plan("enable", "fail")
	m.start("apply", m.draft(blockHost)).ends(exitUnconfirmed, "loading failed")
	m.isEmpty()
}

// pfctl -E takes effect but reports a failure, so nobody knows the token.
func TestEnableIsLost(t *testing.T) {
	m := newMachine(t)
	m.plan("enable", "lost")
	m.start("apply", m.draft(blockHost)).ends(exitUnconfirmed, "pf was disabled before and is STILL ENABLED")
	if s := m.state(); s.Rules != "" || !s.Enabled {
		t.Errorf("pf: %+v", s)
	}
}

func TestNewAddressesOfAnUnchangedRuleAreReported(t *testing.T) {
	const note = "connections that are already open may continue for these rules: web."
	m := newMachine(t)
	m.confirm(blockHost)
	if p := m.start("apply", m.draft(blockHost)).asked().answer("yes\n").ends(exitOK); strings.Contains(p.output(), note) {
		t.Errorf("reported without new addresses:\n%s", p.output())
	}
	m.Hosts["a.example.com"] = append(m.Hosts["a.example.com"], netip.MustParseAddr("192.0.2.11"))
	m.configure()
	kills := len(m.calls("kill"))
	m.start("apply", m.draft(blockHost)).asked().answer("yes\n").ends(exitOK, note)
	if len(m.calls("kill")) != kills {
		t.Error("connections were ended")
	}
}

func TestCommitFails(t *testing.T) {
	m := newMachine(t)
	previous(m)
	addresses := m.read("etc/pforte/addresses.json")
	p := m.start("apply", m.draft(blockHost)).asked()
	// The last step of the commit cannot replace a directory; the other files are replaced by then.
	m.must(os.Rename(m.path("etc/pforte/rules.json"), m.path("etc/saved")))
	m.must(os.Mkdir(m.path("etc/pforte/rules.json"), 0o700))
	p.answer("yes\n").ends(exitUnconfirmed, "saving failed")
	if s := m.state(); s.Rules != netRule {
		t.Errorf("loaded: %q", s.Rules)
	}
	if got := m.read("etc/pforte/addresses.json"); got != addresses {
		t.Errorf("addresses of the unconfirmed rules are left:\n%s", got)
	}
	m.must(os.Remove(m.path("etc/pforte/rules.json")))
	m.must(os.Rename(m.path("etc/saved"), m.path("etc/pforte/rules.json")))
	m.run(exitOK, []string{"boot"})
	m.isPrevious()
}

func TestRestoreFails(t *testing.T) {
	m := newMachine(t)
	previous(m)
	p := m.start("apply", m.draft(blockHost)).asked()
	m.plan("load", "fail", "fail", "fail")
	p.answer("no\n").ends(exitStuck, "THE ROLLBACK FAILED",
		"sudo /sbin/pfctl -a com.apple/900.pforte -f "+m.path("run/pforte/previous.conf"))
	if !strings.Contains(m.read("run/pforte/previous.conf"), netRule) {
		t.Error("the file for the manual command does not have the previous rules")
	}
	if got := m.lastApply(); got.Outcome != runstate.OutcomeRestoreFailed || !strings.Contains(got.Reason, "previous.conf") {
		t.Errorf("last apply: %+v", got)
	}
	m.run(exitOK, []string{"refresh"}, "rolled back") // the next command tries again
	m.isPrevious()
}

func TestRestoreOfAnEmptyAnchorFails(t *testing.T) {
	m := newMachine(t)
	p := m.start("apply", m.draft(blockHost)).asked()
	m.plan("flush", "fail", "fail", "fail")
	p.answer("no\n").ends(exitStuck, "sudo /sbin/pfctl -a com.apple/900.pforte -F rules")
	m.run(exitOK, []string{"boot"}, "rolled back")
	m.isEmpty()
}

func TestHostNameKeepsItsLastAddresses(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockHost)
	m.Hosts = nil
	m.configure()
	m.start("apply", m.draft(blockHost, blockNet)).asked().answer("yes\n").
		ends(exitOK, `a.example.com does not resolve ("no such host\x1b[31m"), its addresses from`)
	if got := m.state().Tables["r_web"]; !slices.Equal(got, []string{"192.0.2.10", "2001:db8::10"}) {
		t.Errorf("table: %v", got)
	}
}

func TestUnknownHostNameStopsTheApply(t *testing.T) {
	m := newMachine(t)
	m.Hosts = nil
	m.configure()
	m.start("apply", m.draft(blockHost)).ends(exitFailed, "host a.example.com does not resolve")
	m.isEmpty()
}

func TestDamagedConfirmedRulesCanBeReplaced(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.must(os.WriteFile(m.path("etc/pforte/rules.json"), []byte("{"), 0o600))
	m.start("apply", m.draft(blockNet)).asked().answer("yes\n").ends(exitOK, "will be replaced")
	m.isPrevious()
}

func TestMissingAnchorPointIsReported(t *testing.T) {
	m := newMachine(t)
	m.change(func(s *pftest.State) { s.Main = "pass all\n" })
	m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(exitUnconfirmed, "these rules will have no effect")
}
