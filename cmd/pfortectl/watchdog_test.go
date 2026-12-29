// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jC3rny/pforte/internal/helper/runstate"
)

func (m *machine) kill(pid int, signal syscall.Signal) {
	m.t.Helper()
	m.must(syscall.Kill(pid, signal))
}

// stop returns when the process has really stopped. kill comes back before that, and the threads of the
// process still run for a moment.
func (m *machine) stop(pid int) {
	m.t.Helper()
	m.kill(pid, syscall.SIGSTOP)
	m.eventually("the stop", func() bool {
		list, err := exec.Command("ps", "-eL", "-o", "pid=,state=").Output()
		m.must(err)
		threads, stopped := 0, 0
		for line := range strings.Lines(string(list)) {
			if fields := strings.Fields(line); fields[0] == strconv.Itoa(pid) {
				threads++
				if fields[1] == "T" {
					stopped++
				}
			}
		}
		return threads > 0 && stopped == threads
	})
}

func (m *machine) rolledBackAlone() {
	m.t.Helper()
	m.idle()
	m.isPrevious()
	if got := m.lastApply().Outcome; got != runstate.OutcomeRolledBack {
		m.t.Errorf("last apply: %s", got)
	}
}

func TestForegroundIsKilled(t *testing.T) {
	m := newMachine(t)
	previous(m)
	p := m.start("apply", m.draft(blockHost)).asked()
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.rolledBackAlone()
}

func TestForegroundIsKilledDuringTheLoad(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.plan("load", "slow")
	loads := len(m.calls("load"))
	p := m.start("apply", m.draft(blockHost))
	m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.rolledBackAlone()
}

func TestForegroundIsKilledBeforeTheLoad(t *testing.T) {
	m := newMachine(t)
	previous(m)
	checks := len(m.calls("check"))
	m.plan("check", "slow")
	p := m.start("apply", m.draft(blockHost))
	m.eventually("the check", func() bool { return len(m.calls("check")) > checks })
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.idle()
	m.isPrevious()
	if got := m.lastApply().Outcome; got != runstate.OutcomeConfirmed {
		t.Errorf("last apply: %s", got) // still the one before, nothing was started
	}
}

// Consent was given completely, so the rules stay although nobody is there to read the result.
func TestForegroundIsKilledAfterTheConfirmation(t *testing.T) {
	m := newMachine(t)
	previous(m)
	p := m.start("apply", m.draft(blockHost)).asked()
	m.plan("Anchors", "slow") // the first call after the rules are saved
	p.answer("yes\n")
	m.eventually("the commit", func() bool { return strings.Contains(m.read("etc/pforte/rules.json"), `"web"`) })
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.idle()
	if s := m.state(); s.Rules != webRule {
		t.Errorf("loaded: %q", s.Rules)
	}
	if got := m.lastApply().Outcome; got != runstate.OutcomeConfirmed {
		t.Errorf("last apply: %s", got)
	}
	m.isSettled()
}

// A lost terminal: the whole foreground group gets SIGHUP.
func TestSignalsToTheForegroundGroup(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			m := newMachine(t)
			previous(m)
			p := m.start("apply", m.draft(blockHost)).asked()
			dog := m.watchdog()
			if group, err := syscall.Getpgid(dog); err != nil || group != dog {
				t.Errorf("the watchdog is in group %d: %v", group, err)
			}
			m.kill(-p.cmd.Process.Pid, signal)
			p.ends(exitUnconfirmed, "Interrupted, rolling back.")
			m.rolledBackAlone()
		})
	}
}

func TestWatchdogIgnoresSignals(t *testing.T) {
	m := newMachine(t)
	p := m.start("apply", m.draft(blockHost)).asked()
	dog := m.watchdog()
	for _, signal := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT} {
		m.kill(dog, signal)
	}
	p.answer("yes\n").ends(exitOK)
}

func TestWatchdogIsKilled(t *testing.T) {
	m := newMachine(t)
	previous(m)
	p := m.start("apply", m.draft(blockHost)).asked()
	m.kill(m.watchdog(), syscall.SIGKILL)
	p.ends(exitUnconfirmed, "the watchdog ended unexpectedly")
	m.isPrevious()
}

// A pfctl of the dead watchdog must not load the new rules after the foreground restored the old ones.
func TestWatchdogIsKilledDuringTheLoad(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.plan("load", "slow")
	loads := len(m.calls("load"))
	p := m.start("apply", m.draft(blockHost))
	m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
	m.kill(m.watchdog(), syscall.SIGKILL)
	p.ends(exitUnconfirmed, "the watchdog ended unexpectedly")
	time.Sleep(time.Second) // longer than the slow load
	m.isPrevious()
}

// The rename of rules.json is the commit: the watchdog dies right after it.
func TestWatchdogIsKilledAfterTheCommit(t *testing.T) {
	m := newMachine(t)
	previous(m)
	p := m.start("apply", m.draft(blockHost)).asked()
	m.plan("Anchors", "hang")
	reads := len(m.calls("Anchors"))
	p.answer("yes\n")
	m.eventually("the first call after the commit", func() bool { return len(m.calls("Anchors")) > reads })
	m.kill(m.watchdog(), syscall.SIGKILL)
	p.ends(exitOK, "after the rules were saved")
	if s := m.state(); s.Rules != webRule {
		t.Errorf("loaded: %q", s.Rules)
	}
	m.isSettled()
	m.run(exitOK, []string{"refresh"}) // the state is complete
}

// Confirming the rules that are confirmed already replaces the file by an equal one. That must not
// count as confirmed before it happens.
func TestWatchdogIsKilledWhileTheConfirmedRulesAreAppliedAgain(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.run(exitOK, []string{"off"})
	p := m.start("apply", m.draft(blockNet)).asked()
	m.kill(m.watchdog(), syscall.SIGKILL)
	p.ends(exitUnconfirmed)
	if s := m.state(); s.Rules != "" || s.Enabled {
		t.Errorf("not switched off: %+v", s)
	}
}

func TestBothAreKilled(t *testing.T) {
	m := newMachine(t)
	previous(m)
	p := m.start("apply", m.draft(blockHost)).asked()
	dog := m.watchdog()
	m.stop(p.cmd.Process.Pid) // so that it cannot take over
	m.kill(dog, syscall.SIGKILL)
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.idle()
	if s := m.state(); s.Rules != webRule {
		t.Fatalf("loaded: %q", s.Rules)
	}
	m.run(exitOK, []string{"status"}, "waits for its confirmation, or was killed", "the next apply, boot or refresh rolls it back", "NOT the confirmed rules")
	m.run(exitOK, []string{"refresh"}, "an earlier apply was interrupted without a confirmation")
	m.isPrevious()
}

// The lock is held by the last pfctl too, so the next command cannot come in between.
func TestBothAreKilledDuringTheLoad(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.plan("load", "hang")
	loads := len(m.calls("load"))
	p := m.start("apply", m.draft(blockHost))
	m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
	dog := m.watchdog()
	m.stop(p.cmd.Process.Pid)
	m.kill(dog, syscall.SIGKILL)
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.run(exitFailed, []string{"boot"}, "another pfortectl command")
	m.kill(-dog, syscall.SIGKILL) // the pfctl is still in the group of the watchdog
	m.idle()
	m.run(exitOK, []string{"boot"}, "interrupted without a confirmation")
	m.isPrevious()
}

// The watchdog dies without a trace of the reference that it has just taken.
func TestLostApplyLeavesPFEnabled(t *testing.T) {
	m := newMachine(t)
	p := m.start("apply", m.draft(blockHost)).asked()
	dog := m.watchdog()
	m.stop(p.cmd.Process.Pid)
	m.kill(dog, syscall.SIGKILL)
	m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
	m.idle()
	m.must(os.Remove(m.path("run/pforte/token")))
	m.run(exitOK, []string{"boot"}, "its rules were rolled back; pf was disabled before and is STILL ENABLED")
	if s := m.state(); s.Rules != "" || !s.Enabled {
		t.Errorf("pf: %+v", s)
	}
}

// The next command finds the rules of a lost apply and cannot take them back.
func TestRecoverFails(t *testing.T) {
	for _, command := range []string{"apply", "boot", "refresh"} {
		t.Run(command, func(t *testing.T) {
			m := newMachine(t)
			previous(m)
			p := m.start("apply", m.draft(blockHost)).asked()
			dog := m.watchdog()
			m.stop(p.cmd.Process.Pid)
			m.kill(dog, syscall.SIGKILL)
			m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
			m.idle()
			m.plan("load", "fail", "fail", "fail")
			args := []string{command}
			if command == "apply" {
				args = append(args, m.draft(sshRule))
			}
			byHand := "sudo /sbin/pfctl -a com.apple/900.pforte -f " + m.path("run/pforte/previous.conf")
			m.run(exitStuck, args, "THE ROLLBACK FAILED, the unconfirmed rules may still be active", "\n  "+byHand+"\n")
			if got := m.lastApply(); got.Outcome != runstate.OutcomeRestoreFailed || !strings.Contains(got.Reason, byHand) {
				t.Errorf("last apply: %+v", got)
			}
			m.run(exitOK, []string{"boot"}, "rolled back") // the job is still there
			m.isPrevious()
		})
	}
}

// Without its record nothing can roll a lost apply back, so every command points to off.
func TestRecordOfALostApplyIsUnusable(t *testing.T) {
	for name, damage := range map[string]func(m *machine, record string){
		"damaged": func(m *machine, record string) { m.must(os.WriteFile(record, []byte("{"), 0o600)) },
		"writable by others": func(m *machine, record string) {
			m.must(syscall.Chmod(record, 0o666))
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			previous(m)
			p := m.start("apply", m.draft(blockHost)).asked()
			dog := m.watchdog()
			m.stop(p.cmd.Process.Pid)
			m.kill(dog, syscall.SIGKILL)
			m.kill(p.cmd.Process.Pid, syscall.SIGKILL)
			m.idle()
			damage(m, m.path("run/pforte/apply.json"))
			off := "take all rules of pforte out of pf with: sudo " + m.path("usr/local/libexec/pfortectl") + " off\n"
			for _, args := range [][]string{{"apply", m.draft(sshRule)}, {"boot"}, {"refresh"}} {
				m.run(exitStuck, args, "the unconfirmed rules may still be active", "the record of an earlier apply", off)
			}
			if s := m.state(); s.Rules != webRule {
				t.Errorf("loaded: %q", s.Rules)
			}
			text := m.run(exitOK, []string{"status"}, "NOT the confirmed rules", "Problem: the record of an earlier apply", off).output()
			if strings.Contains(text, "rolls it back") {
				t.Errorf("status promises a rollback:\n%s", text)
			}
			if m.status().ApplyPending {
				t.Error("still pending for programs that read the status")
			}
			m.run(exitOK, []string{"off"})
			m.run(exitOK, []string{"boot"})
			m.isPrevious()
		})
	}
}

// Stands for a machine that slept: the answer is already there when the watchdog runs again.
func TestLateConfirmationLoses(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.Countdown = 5 * time.Second
	m.configure()
	p := m.start("apply", m.draft(blockHost)).asked()
	dog := m.watchdog()
	m.stop(dog)
	p.answer("yes\n")
	time.Sleep(m.Countdown + 200*time.Millisecond)
	m.kill(dog, syscall.SIGCONT)
	p.ends(exitUnconfirmed)
	m.isPrevious()
}

func TestStuckWatchdogIsReplaced(t *testing.T) {
	m := newMachine(t)
	previous(m)
	m.Countdown, m.Grace = 5*time.Second, 5*time.Second
	m.configure()
	p := m.start("apply", m.draft(blockHost)).asked()
	m.stop(m.watchdog())
	p.ends(exitUnconfirmed, "the watchdog did not answer")
	m.isPrevious()
}

func TestWatchdogStartedByHand(t *testing.T) {
	m := newMachine(t)
	previous(m)
	before := len(m.calls("load"))
	m.run(exitFailed, []string{"apply-watchdog"}, "only started by apply")

	// Even with pipes at the right places there is no lock of an apply.
	reader, writer, err := os.Pipe()
	m.must(err)
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	helper := m.path("usr/local/libexec/pfortectl")
	cmd := &exec.Cmd{Path: helper, Args: []string{helper, asHelper, m.root, "apply-watchdog"},
		ExtraFiles: []*os.File{reader, reader, writer, writer}}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "only started by apply") {
		t.Errorf("%v: %s", err, out)
	}
	if len(m.calls("load")) != before {
		t.Error("something was loaded")
	}
	m.isPrevious()
}
