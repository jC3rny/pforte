// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package privileged runs pfortectl through sudo, the only place of the UI that does. There is no
// shell in between, and the password never comes near this program: sudo asks for it in the terminal.
//
// session.go is the usual way, for a sudo that remembers the password: pfortectl runs beside the UI and
// talks to it through pipes. handover.go has the commands that need the terminal.
package privileged

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/rules"
)

const (
	maxReport = 16 << 20
	maxErrors = 16 << 10
)

// Runner has the absolute paths of the programs.
type Runner struct {
	Sudo   string
	Helper string
}

// Installed returns an error with the next step when pfortectl is missing.
func (r Runner) Installed() error {
	if _, err := os.Stat(r.Helper); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("pfortectl is not installed. In the directory of the download run: sudo ./pfortectl install (missing: %s)", r.Helper)
	}
	return nil
}

// Compatible is Installed, and pfortectl has the options that the UI needs and knows every field of a
// rule. Its help needs no root, so an old one is noticed before sudo asks for a password. One that slips
// through refuses the options or the draft.
func (r Runner) Compatible() error {
	if err := r.Installed(); err != nil {
		return err
	}
	cmd := &exec.Cmd{Path: r.Helper, Args: []string{r.Helper, "help"}}
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("pfortectl does not run (%w), nothing was changed", err)
	}
	options, fields := false, []string(nil)
	for line := range strings.Lines(string(out)) {
		options = options || strings.Contains(line, " apply ") && strings.Contains(line, "[--json]")
		if list, ok := strings.CutPrefix(line, report.FieldsPrefix); ok {
			fields = strings.Fields(list)
		}
	}
	unknown := func(f rules.Field) bool { return !slices.Contains(fields, string(f)) }
	if !options || slices.ContainsFunc(rules.RuleFields(), unknown) {
		return errors.New(Mismatch.String())
	}
	return nil
}

// command runs the helper with sudo in the terminal, which sudo needs to ask for the password.
func (r Runner) command(args ...string) *exec.Cmd {
	return &exec.Cmd{Path: r.Sudo, Args: append([]string{r.Sudo, r.Helper}, args...)}
}

// quiet runs the helper with a sudo that fails rather than asks. In a process group of its own it is in
// the background of the terminal, so it cannot take keys from the UI. It must stay in the session:
// sudo remembers the password per terminal.
func (r Runner) quiet(args ...string) *exec.Cmd {
	return &exec.Cmd{Path: r.Sudo, Args: append([]string{r.Sudo, "-n", r.Helper}, args...),
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
}

// Remembers returns nil when sudo runs pfortectl without asking for a password.
func (r Runner) Remembers() error { return r.quiet("version").Run() }

// QuietStatus asks for the live state without the terminal. It fails when sudo needs a password.
func (r Runner) QuietStatus() (report.Status, error) {
	return readStatus(r.quiet("status", "--json"), nil)
}

// Outcome is how an apply ended.
type Outcome uint8

const (
	NotStarted Outcome = iota // sudo did not run
	NoPassword                // sudo was refused or cancelled
	Confirmed
	Refused     // the draft was not loaded: sudo said no, or pfortectl found a problem
	Mismatch    // pfortectl does not know the arguments, it is of another version
	RolledBack  // not confirmed, the previous rules are active
	Stuck       // the rollback failed, the new rules may be active
	Interrupted // it ended without an exit code that says anything
)

var outcomes = map[int]Outcome{0: Confirmed, 1: Refused, 2: Mismatch, 3: RolledBack, 4: Stuck}

func (o Outcome) String() string {
	switch o {
	case NoPassword:
		return "Nothing was changed: sudo was refused or cancelled."
	case Confirmed:
		return "The new rules are confirmed and active."
	case Refused:
		return "The draft was not loaded: sudo refused, or pfortectl found a problem before that."
	case Mismatch:
		return "Nothing was changed: this pfortectl does not match pforte. Install the pfortectl of the same version: " +
			"in the directory of the download run sudo ./pfortectl install"
	case RolledBack:
		return "Not confirmed: the previous rules are active again. The draft is kept."
	case Stuck:
		return "THE ROLLBACK FAILED: rules that you did not confirm may still be active."
	case Interrupted:
		return "The apply ended early. Its watchdog rolls rules back that were not confirmed. Check the status."
	default:
		return "Nothing was changed: sudo could not be started."
	}
}

// Title is for the window that says it.
func (o Outcome) Title() string {
	switch o {
	case Confirmed:
		return "<Confirmed>"
	case RolledBack:
		return "<Rolled back>"
	default:
		return "<Apply failed>"
	}
}

// End is an Outcome and what sudo and pfortectl printed about it. That is text of other programs, not
// cleaned.
type End struct {
	Outcome Outcome
	Printed string
}

// ended reads how a command went from what its Run or Wait returned.
func ended(err error, printed *limited) End {
	end := End{Confirmed, strings.TrimSpace(printed.kept.String())}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		var known bool
		if end.Outcome, known = outcomes[exit.ExitCode()]; !known {
			end.Outcome = Interrupted
		}
	default:
		end.Outcome, end.Printed = NotStarted, strings.TrimSpace(err.Error()+"\n"+end.Printed)
	}
	return end
}

// limited keeps the first max bytes. It never fails, so that the program can write to its end. The
// buffer is not embedded: its ReadFrom would go around the limit.
type limited struct {
	kept bytes.Buffer
	max  int
	full bool
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.max - l.kept.Len(); len(p) > room {
		l.full = true
		_, _ = l.kept.Write(p[:room])
		return len(p), nil
	}
	return l.kept.Write(p)
}
