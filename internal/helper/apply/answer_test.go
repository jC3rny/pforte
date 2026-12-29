// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

// typist sends a line after each pause, on a clock that only its own input moves.
type typist struct {
	clock  time.Time
	pauses []time.Duration
	repeat bool // the last pause again and again
	next   time.Time
	reads  int
	result func() (int, error) // of a read
}

func (s *typist) schedule() {
	if len(s.pauses) == 0 {
		s.next = s.clock.Add(time.Hour)
		return
	}
	s.next = s.clock.Add(s.pauses[0])
	if len(s.pauses) > 1 || !s.repeat {
		s.pauses = s.pauses[1:]
	}
}

func (s *typist) input() input {
	s.schedule()
	return input{
		ready: func(timeout time.Duration) (bool, error) {
			if limit := s.clock.Add(timeout); s.next.After(limit) {
				s.clock = limit
				return false, nil
			}
			s.clock = s.next
			return true, nil
		},
		read: func([]byte) (int, error) {
			s.reads++
			s.schedule()
			return s.result()
		},
		now: func() time.Time { return s.clock },
	}
}

func TestDrain(t *testing.T) {
	const ms = time.Millisecond
	line := func() (int, error) { return len("yes\n"), nil }
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		pauses []time.Duration
		repeat bool
		result func() (int, error)
		reads  int // -1 for any number
		fails  bool
	}{
		"silent":                      {nil, false, line, 0, false},
		"some lines, then silent":     {[]time.Duration{0, 0, 50 * ms}, false, line, 3, false},
		"a line after the silence":    {[]time.Duration{0, quiet + ms}, false, line, 1, false},
		"endless, 1 ms apart":         {[]time.Duration{ms}, true, line, -1, true},
		"endless, just not silent":    {[]time.Duration{quiet}, true, line, -1, true},
		"endless, but with a silence": {[]time.Duration{quiet + ms}, true, line, 0, false},
		"end of the input":            {[]time.Duration{0}, true, func() (int, error) { return 0, nil }, 1, false},
		"ready without a text":        {[]time.Duration{ms}, true, func() (int, error) { return -1, syscall.EAGAIN }, -1, true},
		"read fails":                  {[]time.Duration{0}, true, func() (int, error) { return -1, broken }, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := &typist{clock: time.Unix(0, 0), pauses: c.pauses, repeat: c.repeat, result: c.result}
			// Without its limit drain would never return, so the clock ends the test.
			in := s.input()
			ready := in.ready
			in.ready = func(timeout time.Duration) (bool, error) {
				if s.clock.After(time.Unix(0, 0).Add(2 * maxDiscard)) {
					t.Fatal("reads on after the limit")
				}
				return ready(timeout)
			}
			if err := drain(in); (err != nil) != c.fails {
				t.Errorf("error: %v", err)
			}
			if c.reads >= 0 && s.reads != c.reads {
				t.Errorf("%d reads, want %d", s.reads, c.reads)
			}
			if spent := s.clock.Sub(time.Unix(0, 0)); spent > maxDiscard+quiet {
				t.Errorf("took %s", spent)
			}
		})
	}
}
