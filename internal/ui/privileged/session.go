// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package privileged

import (
	"bufio"
	"io"
	"os/exec"

	"github.com/jC3rny/pforte/internal/helper/report"
)

// maxEvent is the longest line that pfortectl may send: a list of all rules fits.
const maxEvent = 1 << 20

// Session is a running pfortectl apply that talks to the UI through pipes. When this program ends for
// whatever reason, the pipe closes, and pfortectl takes that as no.
type Session struct {
	cmd     *exec.Cmd
	answers io.WriteCloser
	events  io.ReadCloser
	scanner *bufio.Scanner
	errors  *limited
	fault   error // why nothing more is read
}

// Start applies the draft at path, an absolute path that is not a link, with the hash of the content that
// the user has reviewed. sudo must not need a password, see Remembers.
func (r Runner) Start(path, sha256 string) (*Session, error) {
	s := &Session{cmd: r.quiet("apply", path, "--sha256", sha256, "--json"), errors: &limited{max: maxErrors}}
	s.cmd.Stderr = s.errors
	var err error
	if s.answers, err = s.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if s.events, err = s.cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	s.scanner = bufio.NewScanner(s.events)
	s.scanner.Buffer(nil, maxEvent)
	return s, s.cmd.Start()
}

// Next waits for the next event. It returns false when there is none any more. What cannot be understood
// ends the apply: without a question that the user has seen nothing may be confirmed.
func (s *Session) Next() (report.Event, bool) {
	if s.fault != nil || !s.scanner.Scan() {
		if s.fault == nil {
			s.fault = s.scanner.Err()
		}
		return report.Event{}, false
	}
	e, err := report.DecodeEvent(s.scanner.Bytes())
	s.fault = err
	return e, err == nil
}

// End waits until pfortectl has ended.
func (s *Session) End() End {
	if s.fault != nil {
		s.Reject()
		_, _ = io.Copy(io.Discard, s.events) // it must not wait for a reader
	}
	end := ended(s.cmd.Wait(), s.errors)
	if s.fault != nil {
		end.Printed = s.fault.Error() + "\n" + end.Printed
	}
	return end
}

// Confirm keeps the new rules. If pfortectl is gone, its end says what happened.
func (s *Session) Confirm() { _, _ = io.WriteString(s.answers, "yes\n") }

// Reject brings the previous rules back. pfortectl sees the same as when this program dies.
func (s *Session) Reject() { _ = s.answers.Close() }
