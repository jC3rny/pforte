// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"os"
	"testing"
	"time"

	"github.com/jC3rny/pforte/internal/helper/host"
)

func TestCountdown(t *testing.T) {
	start := time.Now()
	c := newCountdown(30*time.Second, start)
	for after, want := range map[time.Duration]bool{0: false, 29 * time.Second: false, 30 * time.Second: true, time.Hour: true} {
		if got := c.over(start.Add(after)); got != want {
			t.Errorf("over after %s: %v", after, got)
		}
	}
}

func TestElapsedTakesTheClockThatWentFurther(t *testing.T) {
	for name, c := range map[string]struct{ monotonic, wall, want time.Duration }{
		"slept for an hour":           {5 * time.Second, time.Hour, time.Hour},
		"time of day was set back":    {31 * time.Second, -time.Hour, 31 * time.Second},
		"both agree":                  {time.Second, time.Second, time.Second},
		"time of day was set forward": {time.Second, 40 * time.Second, 40 * time.Second},
	} {
		if got := elapsed(c.monotonic, c.wall); got != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// The clock is moved by hand and the ticker never fires, so only the answer itself is judged.
func TestAwaitJudgesTheAnswer(t *testing.T) {
	const expired = "the confirmation came too late"
	for name, c := range map[string]struct {
		sent   string
		passed time.Duration
		want   string
	}{
		"in time":               {"commit\n", 29 * time.Second, ""},
		"at the very end":       {"commit\n", 30 * time.Second, expired},
		"too late":              {"commit\n", time.Hour, expired},
		"rollback":              {"rollback\n", 0, "it was not confirmed"},
		"consent with more":     {"commit now\n", 0, "it was not confirmed"},
		"consent without end":   {"commit", 0, "the terminal or the foreground process went away"},
		"nothing":               {"", 0, "the terminal or the foreground process went away"},
		"endless line":          {"commitcommitcommitcommitcommitcommit\n", 0, "the terminal or the foreground process went away"},
		"consent on a new line": {"\ncommit\n", 0, "it was not confirmed"},
	} {
		t.Run(name, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()
			if _, err := writer.WriteString(c.sent); err != nil {
				t.Fatal(err)
			}
			_ = writer.Close()
			start := time.Now()
			w := &watchdog{commands: reader, h: &host.Host{
				Timing: host.Timing{Countdown: 30 * time.Second, Tick: time.Hour},
				Now:    func() time.Time { return start.Add(c.passed) },
			}}
			if got := w.await(newCountdown(30*time.Second, start)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
