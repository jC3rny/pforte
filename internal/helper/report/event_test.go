// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package report

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDecodeEvent(t *testing.T) {
	for _, want := range []Event{
		{Kind: EventMessage, Text: "Note: x."},
		{Kind: EventQuestion, Ends: time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC), Seconds: 30},
		{Kind: EventStuck, Repair: RepairOff, Command: "sudo x off"},
		{Kind: "something new"},
	} {
		line, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := DecodeEvent(line); err != nil || got != want {
			t.Errorf("%s gives %+v, %v", line, got, err)
		}
	}
	for name, line := range map[string]string{
		"not JSON": "The new rules are active", "no kind": `{"text": "x"}`, "empty": "", "a number": "1",
		"question without an end":     `{"event": "question", "seconds": 30}`,
		"question without its length": `{"event": "question", "ends": "2026-01-02T03:04:05Z"}`,
	} {
		if e, err := DecodeEvent([]byte(line)); err == nil {
			t.Errorf("%s: accepted as %+v", name, e)
		}
	}
}
