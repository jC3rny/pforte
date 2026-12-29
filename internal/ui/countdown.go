// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/rules"
)

// timer is the countdown as far as it can be known here. The real one belongs to pfortectl.
type timer struct {
	length time.Duration
	left   time.Duration // when the question came
	came   time.Time
	ends   time.Time // time of day
}

func newTimer(e report.Event, now time.Time) timer {
	t := timer{length: time.Duration(e.Seconds) * time.Second, came: now, ends: e.Ends}
	t.left = min(e.Ends.Sub(now.Round(0)), t.length)
	return t
}

// remaining is never more than what is really left: the clock that went further counts, as in pfortectl.
func (t timer) remaining(now time.Time) time.Duration {
	return max(min(t.left-now.Sub(t.came), t.ends.Sub(now.Round(0))), 0)
}

const barWidth = 40

func (a *applying) countdownLines(now time.Time) []line {
	left := a.timer.remaining(now)
	if left == 0 {
		return lines(strong, "The time is over, the previous rules come back ...")
	}
	full := int(barWidth * left / a.timer.length)
	return []line{
		styled(strong, "Active for "+seconds(left)),
		{{"[", plain}, {strings.Repeat("█", full), caution}, {strings.Repeat("░", barWidth-full), quiet}, {"]", plain}},
	}
}

// smallHint is for a terminal that is too small for the window. It is empty when nothing can be stopped.
func (a *applying) smallHint(now time.Time) string {
	switch {
	case !a.waiting():
		return ""
	case a.phase == loading:
		return "An apply is running, esc rolls it back. "
	case a.timer.remaining(now) == 0:
		return "The time is over, the previous rules come back. "
	}
	return fmt.Sprintf("COUNTDOWN: the new rules are active for %s. esc rolls back now. ", seconds(a.timer.remaining(now)))
}

func seconds(d time.Duration) string {
	if n := int(d / time.Second); n != 1 {
		return fmt.Sprintf("%d more seconds", n)
	}
	return "1 more second"
}

// scrollKeys scroll the messages. Others that scroll elsewhere belong to the answer here.
var scrollKeys = []string{"up", "down", "pgup", "pgdown"}

// lines are the messages of pfortectl, the only part that may be longer than the window.
func (a *applying) lines(width int) []line {
	var out []line
	for i, said := range a.messages {
		if i > 0 {
			out = append(out, line{})
		}
		out = append(out, wrapped(said.style, said.text, width)...)
	}
	return out
}

const (
	askYes      = "Type yes to keep them: "
	belowAnswer = 2 // lines of the foot
)

// foot is everything that must be visible whatever the messages are: the time, how to test the rules and
// the question.
func (a *applying) foot(width int, now time.Time) []line {
	status := func(s string) []line { return []line{{}, styled(plain, s), {}} }
	switch a.phase {
	case asking:
		return append(status("Asking sudo ..."), centred(line{{"esc", shortcut}, {" stop", quiet}}, width))
	case handover:
		return status("Asking sudo ...")
	case loading:
		return append(status("pfortectl checks and loads the rules ..."), centred(line{{"esc", shortcut}, {" roll back", quiet}}, width))
	case saving:
		return status("Saving the new rules ...")
	case undoing:
		return status("Bringing the previous rules back ...")
	}
	out := append([]line{{}}, a.countdownLines(now)...)
	out = append(append(out, line{}), wrapped(plain, rules.Advice(a.set), width)...)
	out = append(out, wrapped(quiet, "A connection that is already open proves nothing, pf lets it continue.", width)...)
	return append(out, line{}, line{{askYes, strong}, {a.answer.String(), plain}}, styled(caution, a.hint),
		centred(line{{"enter", shortcut}, {" keep            ", quiet}, {"esc", shortcut}, {" roll back now", quiet}}, width))
}
