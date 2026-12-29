// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package privileged

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/ui/text"
)

// terminal is what Bubble Tea hands over while a command runs. The commands below have the methods of
// tea.ExecCommand.
type terminal struct {
	in       io.Reader
	out, err io.Writer
}

func (t *terminal) SetStdin(in io.Reader)       { t.in = in }
func (t *terminal) SetStdout(out io.Writer)     { t.out = out }
func (t *terminal) SetStderr(err io.Writer)     { t.err = err }
func (t *terminal) say(format string, a ...any) { _, _ = fmt.Fprintf(t.out, format+"\n", a...) }

// tee shows errors at once, because "Sorry, try again" is of use only then, and keeps them.
func (t *terminal) tee() (io.Writer, *limited) {
	kept := &limited{max: maxErrors}
	if t.err == nil {
		return kept, kept
	}
	return io.MultiWriter(t.err, kept), kept
}

// Password lets sudo ask for the password and remember it.
type Password struct {
	terminal
	cmd *exec.Cmd
}

func (r Runner) Password() *Password {
	return &Password{cmd: &exec.Cmd{Path: r.Sudo, Args: []string{r.Sudo, "-v"}}}
}

// Run returns an error when there is no permission.
func (p *Password) Run() error {
	p.say("pforte: sudo needs your password to run pfortectl.")
	p.cmd.Stdin, p.cmd.Stdout = p.in, p.out
	var kept *limited
	p.cmd.Stderr, kept = p.tee()
	return explained(p.cmd.Run(), kept)
}

// explained prefers what sudo printed to the exit code.
func explained(err error, printed *limited) error {
	if err == nil {
		return nil
	}
	if message := strings.TrimSpace(printed.kept.String()); message != "" {
		return errors.New(message)
	}
	return fmt.Errorf("sudo was refused or cancelled (%w)", err)
}

// Apply hands the terminal to pfortectl apply, for a sudo that never remembers a password. After it, the
// user has to press Enter, because the screen of the UI hides what pfortectl printed.
type Apply struct {
	terminal
	cmd *exec.Cmd
	End End // valid after Run
}

// Apply prepares the same as Start.
func (r Runner) Apply(path, sha256 string) *Apply {
	return &Apply{cmd: r.command("apply", path, "--sha256", sha256)}
}

// Run always returns nil, End has the result.
func (a *Apply) Run() error {
	a.say("pforte: this sudo does not remember passwords, so the apply runs here. sudo asks again.\n")
	a.cmd.Stdin, a.cmd.Stdout = a.in, a.out
	var kept *limited
	a.cmd.Stderr, kept = a.tee()
	a.End = ended(a.cmd.Run(), kept)
	a.say("\npforte: %s", a.End.Outcome)
	if a.End.Outcome == NotStarted {
		a.say("%s", text.Clean(a.End.Printed))
	}
	if a.End.Outcome == Stuck {
		return nil // the UI shows the command and keeps it until the user has read it
	}
	a.say("Press Enter to return to pforte.")
	readLine(a.in) // without a terminal there is nobody to wait for
	return nil
}

// readLine skips one line byte by byte: a buffer would swallow keys that are meant for the UI.
func readLine(in io.Reader) {
	if in == nil {
		return
	}
	for one := make([]byte, 1); ; {
		n, err := in.Read(one)
		if err != nil || n == 1 && one[0] == '\n' {
			return
		}
	}
}

// Status asks pfortectl for the live state in the terminal, so that sudo can ask for the password.
type Status struct {
	terminal
	cmd    *exec.Cmd
	Report report.Status // valid after Run without an error
}

func (r Runner) Status() *Status { return &Status{cmd: r.command("status", "--json")} }

// Run returns an error that says why there is no report.
func (s *Status) Run() error {
	s.say("pforte: running sudo pfortectl status. sudo may ask for your password.")
	s.cmd.Stdin = s.in
	var err error
	s.Report, err = readStatus(s.cmd, s.err)
	return err
}

// readStatus runs a status command. Its errors are kept and, with shown, printed at once too.
func readStatus(cmd *exec.Cmd, shown io.Writer) (report.Status, error) {
	out := &limited{max: maxReport}
	var kept *limited
	cmd.Stdout = out
	cmd.Stderr, kept = (&terminal{err: shown}).tee()
	if err := cmd.Run(); err != nil {
		return report.Status{}, explained(err, kept)
	}
	if out.full {
		return report.Status{}, errors.New("the output of pfortectl status is too large")
	}
	return report.Decode(out.kept.Bytes())
}
