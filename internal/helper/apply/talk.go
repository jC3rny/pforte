// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/helper/rollback"
)

// Format is for whom the output is.
type Format uint8

const (
	Text Format = iota // a person at a terminal
	JSON               // a program, one report.Event per line
)

// talk is how an apply speaks to whoever started it. What is said and when does not depend on the
// format, and neither does what counts as an answer.
type talk struct {
	out    io.Writer
	format Format
}

func (t talk) say(format string, args ...any) {
	t.tell(report.EventMessage, fmt.Sprintf(format, args...))
}

// alert is say for what a program must show before all other messages.
func (t talk) alert(text string) { t.tell(report.EventAlert, text) }

// tell ignores failures: an apply does its work whether or not someone listens.
func (t talk) tell(kind report.EventKind, text string) {
	if t.format == JSON {
		_ = t.send(report.Event{Kind: kind, Text: strings.TrimSpace(text)})
		return
	}
	_, _ = io.WriteString(t.out, text+"\n")
}

// narrate says what a program knows anyway, from the end of the countdown and from the exit code.
func (t talk) narrate(format string, args ...any) {
	if t.format == Text {
		t.say(format, args...)
	}
}

// ask returns an error when nobody can see the question.
func (t talk) ask(advice string, length time.Duration, ends time.Time) error {
	if t.format == JSON {
		return t.send(report.Event{Kind: report.EventQuestion, Ends: ends, Seconds: int(length.Seconds())})
	}
	_, err := fmt.Fprintf(t.out, `The new rules are active for %d seconds.
%s
A connection that is already open proves nothing: pf lets it continue without asking the rules.
If the new connection works, type "yes" and press Enter. Anything else rolls back: `, int(length.Seconds()), advice)
	return err
}

// stuck repeats for a program what the error says in words.
func (t talk) stuck(failed *rollback.Stuck) {
	if t.format == JSON {
		_ = t.send(report.Event{Kind: report.EventStuck, Repair: failed.Repair, Command: failed.Command})
	}
}

func (t talk) send(e report.Event) error { return json.NewEncoder(t.out).Encode(e) }
