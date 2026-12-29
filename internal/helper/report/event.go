// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package report

import (
	"encoding/json"
	"errors"
	"time"
)

// Event is one line of pfortectl apply --json. The exit code says how the apply ended, the events say
// what a program that shows it cannot know from that. A reader ignores kinds that it does not know. A
// change that an older reader must not ignore gets another flag, so that the older pfortectl refuses it.
type Event struct {
	Kind EventKind `json:"event"`
	// Text of EventMessage and EventAlert, one or more sentences for the user.
	Text string `json:"text,omitempty"`
	// Ends is when the countdown of EventQuestion is over by the time of day. Seconds is its whole
	// length. The real countdown ends earlier when the clock is set or the machine sleeps, never later.
	Ends    time.Time `json:"ends,omitzero"`
	Seconds int       `json:"seconds,omitempty"`
	// Repair and Command of EventStuck: what the command to run by hand does.
	Repair  Repair `json:"repair,omitempty"`
	Command string `json:"command,omitempty"`
}

// EventKind says what happened.
type EventKind string

const (
	EventMessage  EventKind = "message"  // something the user should know
	EventAlert    EventKind = "alert"    // the same, but before everything else: the rules will not do what they say
	EventQuestion EventKind = "question" // the new rules are active, an answer counts from now on
	EventStuck    EventKind = "stuck"    // the rollback failed, the unconfirmed rules may still be active
)

// Repair is what a command does that the user has to run after a failed rollback.
type Repair string

const (
	RepairRestore Repair = "restore" // brings the previous rules back
	RepairOff     Repair = "off"     // takes all rules of pforte out of pf, because the previous ones are lost
)

// DecodeEvent reads one line.
func DecodeEvent(line []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(line, &e); err != nil || e.Kind == "" {
		return Event{}, errors.New("the output of pfortectl apply is not valid")
	}
	if e.Kind == EventQuestion && (e.Ends.IsZero() || e.Seconds <= 0) {
		return Event{}, errors.New("pfortectl apply does not say how long the countdown takes")
	}
	return e, nil
}
