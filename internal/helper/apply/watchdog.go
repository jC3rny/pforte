// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jC3rny/pforte/internal/helper/enable"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/rules"
)

// WatchdogCommand is the hidden command that apply starts itself with.
const WatchdogCommand = "apply-watchdog"

var errByHand = errors.New("this command is internal, it is only started by apply")

type watchdog struct {
	h        *host.Host
	pf       *pf.Client
	state    *runstate.State
	job      rollback.Job
	commands *os.File
	events   *os.File
}

// Watchdog loads the job of its parent, waits for the confirmation and then either saves the rules or
// restores the previous ones. It needs neither the parent nor a terminal for that.
func Watchdog(ctx context.Context, h *host.Host) error {
	// SIGKILL is left; for that there is the foreground process, and the job file for the next command.
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGPIPE,
		syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGALRM)
	var files [4]*os.File
	for i := range files {
		var stat syscall.Stat_t
		fd := lockFD + i
		if syscall.Fstat(fd, &stat) != nil || i > 0 && stat.Mode&syscall.S_IFMT != syscall.S_IFIFO {
			return errByHand
		}
		syscall.CloseOnExec(fd)
		files[i] = os.NewFile(uintptr(fd), "")
	}
	state, err := runstate.Adopt(h, files[0])
	if err != nil {
		return errByHand
	}
	job, found, err := rollback.Load(state)
	if err != nil || !found {
		return errors.Join(errByHand, err)
	}
	w := &watchdog{h, h.PF.Inheriting(files[0], files[aliveFD-lockFD]), state, job,
		files[commandsFD-lockFD], files[eventsFD-lockFD]}
	last := w.run(ctx)
	send(w.events, last)
	return nil
}

func (w *watchdog) run(ctx context.Context) (last event) {
	defer func() {
		if fault := recover(); fault != nil {
			if rollback.Committed(w.h, w.job) {
				last = w.confirmed([]string{fmt.Sprintf("internal error after saving the rules: %v", fault)})
				return
			}
			last = w.rollBack(ctx, fmt.Sprintf("internal error: %v", fault))
		}
	}()
	loading := newCountdown(w.h.Timing.Countdown, w.h.Now())
	if err := w.load(ctx); err != nil {
		return w.rollBack(ctx, "loading failed: "+err.Error())
	}
	// The machine may have slept in between with the new rules active. That is no time to start asking.
	if loading.over(w.h.Now()) {
		return w.rollBack(ctx, "loading took longer than the time for the confirmation")
	}
	// Started before the question can be seen: if this process or the machine stops right after it, an
	// answer from that time must be late, not early.
	countdown := newCountdown(w.h.Timing.Countdown, w.h.Now())
	send(w.events, event{Kind: eventLoaded, Ends: countdown.start.Add(countdown.length)})
	if reason := w.await(countdown); reason != "" {
		return w.rollBack(ctx, reason)
	}
	return w.commit(ctx)
}

func (w *watchdog) load(ctx context.Context) error {
	next, err := w.next()
	if err != nil {
		return err
	}
	text, err := next.Render()
	if err != nil {
		return err
	}
	if err := w.pf.Load(ctx, text); err != nil {
		return err
	}
	live, err := w.pf.Live(ctx)
	if err != nil {
		return err
	}
	if err := live.Shows(text); err != nil {
		return err
	}
	return enable.Take(ctx, w.pf, w.state)
}

// next checks the job like any other input.
func (w *watchdog) next() (store.Rules, error) {
	set, err := rules.Decode(w.job.NewRules)
	if err != nil {
		return store.Rules{}, err
	}
	return store.New(set, w.job.NewHosts)
}

// await returns an empty string for a confirmation, otherwise the reason for the rollback. It decides
// in one place, so a confirmation and the end of the countdown cannot both win: the clock is looked at
// after the answer arrived, and an answer that is late in any way is no answer.
func (w *watchdog) await(countdown countdown) string {
	answers := make(chan string, 1)
	go func() {
		line, err := bufio.NewReaderSize(io.LimitReader(w.commands, maxWord), maxWord).ReadString('\n')
		switch {
		case err != nil:
			answers <- "the terminal or the foreground process went away"
		case line == wordCommit+"\n":
			answers <- ""
		default:
			answers <- "it was not confirmed"
		}
	}()
	ticker := time.NewTicker(w.h.Timing.Tick)
	defer ticker.Stop()
	for {
		select {
		case answer := <-answers:
			if answer == "" && countdown.over(w.h.Now()) {
				return "the confirmation came too late"
			}
			return answer
		case <-ticker.C:
			if countdown.over(w.h.Now()) {
				return fmt.Sprintf("there was no confirmation within %s", w.h.Timing.Countdown)
			}
		}
	}
}

func (w *watchdog) commit(ctx context.Context) event {
	next, err := w.next()
	if err != nil {
		return w.rollBack(ctx, "saving failed: "+err.Error())
	}
	old, err := store.Read(w.h.Config())
	if err != nil {
		old = store.Rules{} // none, or damaged ones that are replaced now
	}
	if err := store.Commit(w.h.Config(), old.Hosts, next); err != nil {
		return w.rollBack(ctx, "saving failed: "+err.Error())
	}
	// From here on the rules are confirmed. Nothing below undoes that.
	var notes []string
	if err := rollback.FinishCommitted(ctx, w.pf, w.state, w.job); err != nil {
		notes = append(notes, "could not update the state: "+err.Error())
	}
	send(w.events, event{Kind: eventCommitted})
	var before store.Rules
	if w.job.Loaded.Content == runstate.Confirmed {
		before = old
	}
	return w.confirmed(append(notes, killStates(ctx, w.pf, before, next)...))
}

func (w *watchdog) confirmed(notes []string) event {
	w.remember(runstate.OutcomeConfirmed, "")
	return event{Kind: eventFinished, Outcome: runstate.OutcomeConfirmed, Notes: notes}
}

func (w *watchdog) rollBack(ctx context.Context, reason string) event {
	return restore(ctx, w.h, w.pf, w.state, w.job, reason)
}

func (w *watchdog) remember(outcome runstate.Outcome, reason string) {
	_ = w.state.SetResult(runstate.Result{Time: w.h.Now(), Outcome: outcome, Reason: reason})
}

// restore is the rollback of both processes. It records the end for a user who lost the terminal.
func restore(ctx context.Context, h *host.Host, client *pf.Client, state *runstate.State, job rollback.Job, reason string) event {
	last := event{Kind: eventFinished, Outcome: runstate.OutcomeRolledBack, Reason: reason}
	notes, err := rollback.Restore(ctx, h, client, state, job)
	last.Notes = notes
	if err != nil {
		last.Outcome = runstate.OutcomeRestoreFailed
		last.Notes = append(last.Notes, err.Error())
		var failed *rollback.Failed
		if errors.As(err, &failed) {
			last.Command = failed.Command()
		}
	}
	result := runstate.Result{Time: h.Now(), Outcome: last.Outcome, Reason: reason}
	if last.Command != "" {
		result.Reason += rollback.ByHand(last.Command)
	}
	_ = state.SetResult(result)
	return last
}

// countdown runs on two clocks. The monotonic one of macOS stands still while the machine sleeps, so
// the time of day is compared too: after a long sleep the time is up at once. A clock that is set
// back is no problem because of the first one, a clock that is set forward only ends it early.
type countdown struct {
	length time.Duration
	start  time.Time
}

func newCountdown(length time.Duration, now time.Time) countdown { return countdown{length, now} }

func (c countdown) over(now time.Time) bool {
	return elapsed(now.Sub(c.start), now.Round(0).Sub(c.start.Round(0))) >= c.length
}

func elapsed(monotonic, wall time.Duration) time.Duration { return max(monotonic, wall) }
