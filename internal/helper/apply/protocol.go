// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"encoding/json"
	"os"
	"time"

	"github.com/jC3rny/pforte/internal/helper/runstate"
)

// The foreground process and the watchdog share the job file, the lock and three pipes:
//
//	commands  one line from the foreground. Only exactly wordCommit is consent. Everything else rolls
//	          back: another line, a line without its end, a closed pipe.
//	events    JSON values from the watchdog, one per line. The last one is eventFinished.
//	alive     nothing is ever written. The watchdog and every pfctl it starts hold it open, so its end
//	          tells that no pfctl of the watchdog can change the anchor any more.
//
// The watchdog finds them at fixed descriptors.
const (
	lockFD = iota + 3
	commandsFD
	eventsFD
	aliveFD
)

const (
	wordCommit   = "commit"
	wordRollback = "rollback"
	maxWord      = 32
)

type eventKind string

const (
	eventLoaded    eventKind = "loaded"    // the new rules are active, the countdown runs
	eventCommitted eventKind = "committed" // the new rules are the confirmed ones
	eventFinished  eventKind = "finished"  // nothing more happens
)

type event struct {
	Kind    eventKind        `json:"event"`
	Ends    time.Time        `json:"ends,omitzero"`     // of eventLoaded: the end of the countdown
	Outcome runstate.Outcome `json:"outcome,omitempty"` // of eventFinished
	Reason  string           `json:"reason,omitempty"`  // why it was rolled back
	Command string           `json:"command,omitempty"` // to run by hand after a failed restore
	Notes   []string         `json:"notes,omitempty"`
}

// send ignores failures: the watchdog does its work whether or not someone listens.
func send(pipe *os.File, e event) { _ = json.NewEncoder(pipe).Encode(e) }

// receive passes on the events. The channel is closed when the watchdog is gone.
func receive(pipe *os.File) <-chan event {
	events := make(chan event, 8)
	go func() {
		defer close(events)
		for decoder := json.NewDecoder(pipe); ; {
			var e event
			if decoder.Decode(&e) != nil {
				return
			}
			events <- e
		}
	}()
	return events
}
