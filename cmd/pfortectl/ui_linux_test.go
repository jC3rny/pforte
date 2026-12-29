// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests join both programs: the UI runs as a process of its own on a pseudo terminal and starts the
// helper, which starts its watchdog. They are here because here is the machine that the helper needs. Only
// pfctl and sudo are not real; how the UI gets on with a real sudo is described in docs/design.md.

// screen is the UI on its terminal.
type screen struct {
	*process
	keyboard *os.File
}

// openUI starts the UI and brings it to the point where pfortectl loads the rules.
func openUI(m *machine) *screen {
	m.t.Helper()
	program := m.path("usr/local/libexec/pfortectl")
	m.script("pfortectl", program, asHelper, m.root)
	m.script("sudo", "/bin/sh", "-c", `[ "$1" != -n ] || shift; exec "$@"`, "sudo")
	keyboard, terminal := m.openTerminal()
	m.must(resize(keyboard, 80, 24))
	s := &screen{&process{m: m}, keyboard}
	s.cmd = &exec.Cmd{Path: program, Args: []string{program, asUI, m.root},
		Env:   []string{"TERM=xterm-256color", "PATH=" + os.Getenv("PATH")},
		Stdin: terminal, Stdout: terminal, Stderr: terminal,
		SysProcAttr: &syscall.SysProcAttr{Setsid: true, Setctty: true}}
	m.must(s.cmd.Start())
	m.must(terminal.Close())
	// The UI asks for the status after every apply and does not wait for it when it ends. That status would
	// still write to the directory that is removed next.
	m.t.Cleanup(func() {
		_ = s.cmd.Process.Kill()
		m.eventually("the end of all processes", func() bool { return m.processes() == 0 })
	})
	go func() {
		for buffer := make([]byte, 4096); ; {
			n, err := keyboard.Read(buffer)
			_, _ = s.Write(buffer[:n])
			if err != nil {
				return
			}
		}
	}()
	s.shows("rules[")
	return s
}

// processes counts those that were started with a path of the machine.
func (m *machine) processes() (n int) {
	m.t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/cmdline")
	m.must(err)
	for _, file := range files {
		if line, err := os.ReadFile(file); err == nil && bytes.Contains(line, []byte(m.root)) { //nolint:gosec // from /proc
			n++
		}
	}
	return n
}

func (s *screen) keys(text string) *screen {
	s.m.t.Helper()
	_, err := s.keyboard.WriteString(text)
	s.m.must(err)
	return s
}

var control = regexp.MustCompile("\x1b(\\[[0-9;?<=>]*[ -/]*[@-~]|[\\]P][^\x07\x1b]*(\x07|\x1b\\\\)|.)")

// shows waits until a text was written to the terminal at any time.
func (s *screen) shows(text string) *screen {
	s.m.t.Helper()
	s.m.eventually("the text "+text, func() bool {
		return strings.Contains(control.ReplaceAllString(s.output(), ""), text) || s.cmd.ProcessState != nil
	})
	return s
}

// apply goes through the window with the changes and waits for the countdown.
func (s *screen) apply() *screen {
	s.m.t.Helper()
	s.keys("A").shows("OK").keys("\r").shows("Type yes to keep them")
	time.Sleep(500 * time.Millisecond) // the UI ignores keys for a moment, and nothing on the screen says so
	return s
}

func TestUIAndHelper(t *testing.T) {
	start := func(t *testing.T) (*machine, *screen) {
		m := newMachine(t)
		previous(m)
		m.draft(blockHost)
		return m, openUI(m)
	}
	t.Run("yes keeps the rules", func(t *testing.T) {
		m, s := start(t)
		s.apply().keys("yes\r").shows("confirmed and active")
		s.keys(":q\r").ends(0)
		if got := m.state().Rules; got != webRule {
			t.Errorf("loaded: %q", got)
		}
		if !strings.Contains(m.read("etc/pforte/rules.json"), `"web"`) {
			t.Error("not saved")
		}
		m.isSettled()
	})
	t.Run("esc", func(t *testing.T) {
		m, s := start(t)
		s.apply().keys("yes\x1b").shows("previous rules are active again")
		m.idle()
		m.isPrevious()
		s.keys(":q\r").ends(0)
	})
	t.Run("a new name needs no countdown", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		m.draft(named(blockNet, "Net 1"))
		loads := len(m.calls("load"))
		s := openUI(m)
		s.keys("A").shows(`name "" -> "Net 1"`).keys("\r").shows("confirmed and active")
		s.keys(":q\r").ends(0)
		if text := m.read("etc/pforte/rules.json"); !strings.Contains(text, "Net 1") || len(m.calls("load")) != loads {
			t.Errorf("%d loads, saved:\n%s", len(m.calls("load"))-loads, text)
		}
		m.isPrevious()
	})
	t.Run("ctrl+c", func(t *testing.T) {
		m, s := start(t)
		s.apply().keys("\x03").ends(0, "Not confirmed: the previous rules are active again")
		m.idle()
		m.isPrevious()
	})
	t.Run("keys from before the question", func(t *testing.T) {
		m, s := start(t)
		release := m.hold("load")
		loads := len(m.calls("load"))
		s.keys("A").shows("OK").keys("\r")
		m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
		s.keys("yes\ryes")
		release()
		s.shows("Type yes to keep them")
		time.Sleep(500 * time.Millisecond)
		s.keys("\r").shows("Only the word yes").keys("\x1b").shows("previous rules are active again")
		m.idle()
		m.isPrevious()
	})
	t.Run("nobody answers", func(t *testing.T) {
		m, s := start(t)
		m.Countdown = 2 * time.Second
		m.configure()
		s.apply().shows("no confirmation within 2s")
		m.idle()
		m.isPrevious()
	})
	for name, signal := range map[string]syscall.Signal{"SIGTERM": syscall.SIGTERM, "SIGINT": syscall.SIGINT} {
		t.Run(name+" right after yes", func(t *testing.T) {
			m, s := start(t)
			s.apply()
			release := m.hold("kill") // the rules are saved then
			s.keys("yes\r").shows("Saving the new rules")
			m.eventually("the commit", func() bool { return strings.Contains(m.read("etc/pforte/rules.json"), `"web"`) })
			m.kill(s.cmd.Process.Pid, signal)
			s.ended()
			s.shows("probably confirmed")
			release()
			m.idle()
			text := control.ReplaceAllString(s.output(), "")
			if strings.Contains(text, "previous rules back") {
				t.Errorf("the last words:\n%s", text)
			}
			if got := m.state().Rules; got != webRule {
				t.Errorf("loaded: %q", got)
			}
		})
	}
	for name, end := range map[string]func(*machine, *screen){
		"the UI is killed":       func(m *machine, s *screen) { m.kill(s.cmd.Process.Pid, syscall.SIGKILL) },
		"the UI is terminated":   func(m *machine, s *screen) { m.kill(s.cmd.Process.Pid, syscall.SIGTERM) },
		"the terminal is closed": func(m *machine, s *screen) { m.must(s.keyboard.Close()) },
	} {
		t.Run(name, func(t *testing.T) {
			m, s := start(t)
			s.apply()
			if m.state().Rules != webRule {
				t.Fatal("the new rules are not loaded")
			}
			begin := time.Now()
			end(m, s)
			m.idle()
			if took := time.Since(begin); took > 20*time.Second {
				t.Errorf("the rollback came only after %s", took)
			}
			m.isPrevious()
		})
	}
}
