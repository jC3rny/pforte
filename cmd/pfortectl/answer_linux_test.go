// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// openTerminal makes a pseudo terminal. What is written to keyboard is typed there.
func (m *machine) openTerminal() (keyboard, terminal *os.File) {
	m.t.Helper()
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	m.must(err)
	m.t.Cleanup(func() { _ = keyboard.Close() })
	ioctl := func(request uintptr, value *int32) {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, keyboard.Fd(), request, uintptr(unsafe.Pointer(value))); errno != 0 {
			m.t.Fatal(errno)
		}
	}
	var unlock, number int32
	ioctl(syscall.TIOCSPTLCK, &unlock)
	ioctl(syscall.TIOCGPTN, &number)
	terminal, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	m.must(err)
	return keyboard, terminal
}

func resize(terminal *os.File, columns, rows uint16) error {
	size := [4]uint16{rows, columns}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, terminal.Fd(), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&size))); errno != 0 {
		return errno
	}
	return nil
}

func (m *machine) startWith(terminal *os.File, session *syscall.SysProcAttr, args ...string) *process {
	m.t.Helper()
	helper := m.path("usr/local/libexec/pfortectl")
	p := &process{m: m}
	p.cmd = &exec.Cmd{
		Path:  helper,
		Args:  append([]string{helper, asHelper, m.root}, args...),
		Stdin: terminal, Stdout: p, Stderr: p,
		SysProcAttr: session,
	}
	m.must(p.cmd.Start())
	m.must(terminal.Close())
	m.t.Cleanup(func() { _ = p.cmd.Process.Kill() })
	return p
}

// onTerminal starts the helper with a new controlling terminal.
func (m *machine) onTerminal(args ...string) *process {
	m.t.Helper()
	keyboard, terminal := m.openTerminal()
	p := m.startWith(terminal, &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}, args...)
	p.in = keyboard
	return p
}

// echoed waits until the terminal has taken the text: writing to the keyboard only passes it on.
func (p *process) echoed(text string) {
	p.m.t.Helper()
	echo := make([]byte, len(strings.ReplaceAll(text, "\n", "\r\n")))
	_, err := io.ReadFull(p.in, echo)
	p.m.must(err)
}

func TestOnlyAnAnswerAfterTheQuestionCounts(t *testing.T) {
	for input, start := range map[string]func(*machine, ...string) *process{
		"terminal": (*machine).onTerminal,
		"pipe":     (*machine).start,
	} {
		for name, c := range map[string]struct {
			before, after string
			code          int
		}{
			"answer after":                {"", "yes\n", exitOK},
			"early line, then the answer": {"no\n", "yes\n", exitOK},
			"early yes, then no":          {"yes\n", "no\n", exitUnconfirmed},
			"early yes without Enter":     {"yes", "\n", exitUnconfirmed},
			"first half early":            {"ye", "s\n", exitUnconfirmed},
			"many early lines":            {strings.Repeat("yes\n", 500), "no\n", exitUnconfirmed},
		} {
			t.Run(input+", "+name, func(t *testing.T) {
				m := newMachine(t)
				previous(m)
				release := m.hold("load")
				loads := len(m.calls("load"))
				p := start(m, "apply", m.draft(blockHost))
				m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
				p.answer(c.before)
				if input == "terminal" {
					p.echoed(c.before)
				}
				release()
				p.asked().answer(c.after).ends(c.code)
				if c.code != exitOK {
					m.isPrevious()
				}
			})
		}
	}
}

// An input without an end never gives an answer. When it is noticed depends on the scheduler: a writer
// that gets no CPU for a while looks silent, and then the question is asked. So the flood cases check
// only what always holds. TestDrain in internal/helper/apply has the limits, with a clock of its own.
func TestEndlessYesIsNoAnswer(t *testing.T) {
	// Always readable without a writer, so here the end is certain.
	t.Run("a device", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		loads := len(m.calls("load"))
		zero, err := os.Open("/dev/zero")
		m.must(err)
		m.startWith(zero, nil, "apply", m.draft(blockHost)).ends(exitFailed, "nothing was changed", "the input does not stop")
		if len(m.calls("load")) != loads {
			t.Error("something was loaded")
		}
		m.isPrevious()
	})
	// Blocks, like yes(1) writes them. A pipe passes them on in pieces that are longer than one answer.
	// Single lines from a writer that pauses are a documented limit: such a line does confirm.
	block := strings.Repeat("yes\n", 2048)
	flood := func(p *process) {
		go func() {
			for {
				if _, err := p.in.WriteString(block); err != nil {
					return
				}
			}
		}()
	}
	t.Run("from the start", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		p := m.start("apply", m.draft(blockHost))
		flood(p)
		if code := p.ended(); code != exitFailed && code != exitUnconfirmed {
			t.Errorf("exit code %d:\n%s", code, p.output())
		}
		m.isPrevious()
	})
	t.Run("from the load", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		release := m.hold("load")
		loads := len(m.calls("load"))
		p := m.start("apply", m.draft(blockHost))
		m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
		p.answer(block)
		flood(p)
		release()
		p.ends(exitUnconfirmed)
		m.isPrevious()
	})
	t.Run("several lines at once after the question", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		m.start("apply", m.draft(blockHost)).asked().answer("yes\nyes\n").ends(exitUnconfirmed)
		m.isPrevious()
	})
}

// The input of a terminal that is gone cannot be discarded. It is not the controlling terminal here,
// otherwise SIGHUP would end the apply first.
func TestTerminalThatCannotBeFlushed(t *testing.T) {
	t.Run("before the load", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		loads := len(m.calls("load"))
		keyboard, terminal := m.openTerminal()
		m.must(keyboard.Close())
		m.startWith(terminal, nil, "apply", m.draft(blockHost)).ends(exitFailed, "nothing was changed")
		if len(m.calls("load")) != loads {
			t.Error("something was loaded")
		}
		m.isPrevious()
	})
	t.Run("before the question", func(t *testing.T) {
		m := newMachine(t)
		previous(m)
		m.plan("load", "slow")
		loads := len(m.calls("load"))
		keyboard, terminal := m.openTerminal()
		p := m.startWith(terminal, nil, "apply", m.draft(blockHost))
		m.eventually("the load", func() bool { return len(m.calls("load")) > loads })
		m.must(keyboard.Close())
		p.ends(exitUnconfirmed, "No answer can be read, rolling back")
		m.isPrevious()
	})
}
