// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package rollback puts the anchor back to what it was before an apply. The job file holds everything
// that is needed for it, so any process with the lock can do it: the watchdog, the foreground process
// when the watchdog died, or the next command when both died.
package rollback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/jC3rny/pforte/internal/helper/enable"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
)

const (
	attempts    = 3
	maxJobBytes = 64 << 20
)

// Job is one apply, from before the load until it is confirmed or rolled back.
type Job struct {
	NewRules    []byte      `json:"new_rules"`    // rules.json to confirm
	NewHosts    store.Hosts `json:"new_hosts"`    // addresses to confirm
	ConfirmedID uint64      `json:"confirmed_id"` // of rules.json before the apply

	Previous  pf.Live         `json:"previous"`   // what the anchor held
	Loaded    runstate.Loaded `json:"loaded"`     // what was known about it
	PFEnabled bool            `json:"pf_enabled"` // before the apply
	HeldToken bool            `json:"held_token"` // pforte had a reference before the apply
}

// Save writes the job. From here on until Finish, a lost apply is rolled back by the next command.
func Save(state *runstate.State, job Job) error {
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	if err := state.Dir().Write(runstate.PreviousFile, job.Previous.Text(), 0o600); err != nil {
		return err
	}
	return state.Dir().Write(runstate.JobFile, data, 0o600)
}

// Load returns the job of a running or lost apply, or false when there is none. For the user an error
// needs what Unusable adds.
func Load(state *runstate.State) (Job, bool, error) {
	var job Job
	data, err := state.Dir().Read(runstate.JobFile, maxJobBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return job, false, nil
	}
	if err != nil {
		return job, false, fmt.Errorf("the record of an earlier apply cannot be read: %w", err)
	}
	if err := json.Unmarshal(data, &job); err != nil {
		return job, false, fmt.Errorf("the record of an earlier apply is damaged: %w", err)
	}
	return job, true, nil
}

// Unusable adds to an error of Load what follows from it: no command can roll that apply back.
func Unusable(h *host.Host, err error) error {
	return fmt.Errorf("%w; it cannot be rolled back and its rules may still be active, take all rules of pforte out of pf with: %s",
		err, offCommand(h))
}

func offCommand(h *host.Host) string { return "sudo " + h.Paths.Helper + " off" }

// Finish forgets the job.
func Finish(state *runstate.State) error {
	return errors.Join(state.Dir().Remove(runstate.JobFile), state.Dir().Remove(runstate.PreviousFile))
}

// Committed reports whether the job got as far as making its rules the confirmed ones. A commit
// replaces rules.json by another file, so equal content alone is not enough.
// Whatever cannot be read counts as not confirmed.
func Committed(h *host.Host, job Job) bool {
	id, err := store.ID(h.Config())
	if err != nil || id == 0 || id == job.ConfirmedID {
		return false
	}
	confirmed, err := store.Read(h.Config())
	return err == nil && bytes.Equal(confirmed.JSON, job.NewRules)
}

// FinishCommitted records a confirmed job: its rules are the loaded ones.
func FinishCommitted(ctx context.Context, client *pf.Client, state *runstate.State, job Job) error {
	live, err := client.Live(ctx)
	if err == nil {
		err = state.SetLoaded(runstate.Confirm(job.NewRules, live))
	}
	return errors.Join(err, Finish(state))
}

// Restore loads the previous content of the anchor and gives back the reference to pf that the apply
// took. It tries several times. On an error the job stays, so that the next command tries again.
// The returned notes are for the user.
func Restore(ctx context.Context, h *host.Host, client *pf.Client, state *runstate.State, job Job) ([]string, error) {
	var err error
	for attempt := 1; ; attempt++ {
		if job.Previous.Empty() {
			err = client.Flush(ctx)
		} else {
			err = client.Load(ctx, job.Previous.Text())
		}
		if err == nil {
			break
		}
		if attempt == attempts {
			return nil, &Failed{job.Previous.Empty(), state.Dir().Path(runstate.PreviousFile), err}
		}
		time.Sleep(h.Timing.RestorePause)
	}
	var notes []string
	if !job.HeldToken {
		notes = release(ctx, client, state, job.PFEnabled)
	}
	// None of the rest can lock anyone out, so it does not make the restore a failed one.
	if err := errors.Join(state.SetLoaded(job.Loaded), Finish(state)); err != nil {
		notes = append(notes, "could not update the state: "+err.Error())
	}
	if confirmed, err := store.Read(h.Config()); err == nil {
		_ = store.Repair(h.Config(), confirmed) // boot does it again
	}
	return notes, nil
}

func release(ctx context.Context, client *pf.Client, state *runstate.State, wasEnabled bool) []string {
	if err := enable.Drop(ctx, client, state); err != nil {
		return []string{"could not give the reference to pf back, pf may stay enabled: " + err.Error()}
	}
	if !wasEnabled {
		// The reference is unknown when pfctl -E worked but was reported as failed, or when the watchdog
		// died before it could write the token down.
		if on, err := client.Enabled(ctx); err != nil {
			return []string{"pf was disabled before, and whether it is now could not be read: " + err.Error()}
		} else if on {
			return []string{"pf was disabled before and is STILL ENABLED: this apply may have left a reference to pf, " +
				"or other software uses it. List the references with: sudo " + pf.Path + " -s References, " +
				"and give one back with: sudo " + pf.Path + " -X <token>"}
		}
		return nil
	}
	// pfctl -e enables pf without a reference. Then ours was the only one, and giving it back has
	// just disabled the pf of someone else.
	if on, err := client.Enabled(ctx); err != nil || on {
		return nil
	}
	if err := enable.Take(ctx, client, state); err != nil {
		return []string{"pf was enabled before and is disabled now, enable it with: sudo pfctl -E: " + err.Error()}
	}
	return []string{"pforte keeps its reference to pf, because nothing else keeps pf enabled"}
}

// Failed says that the previous rules could not be loaded.
type Failed struct {
	empty bool
	file  string
	cause error
}

func (f *Failed) Error() string { return "the previous rules could not be loaded: " + f.cause.Error() }

func (f *Failed) Unwrap() error { return f.cause }

// Command is what the user has to run by hand.
func (f *Failed) Command() string {
	if f.empty {
		return fmt.Sprintf("sudo %s -a %s -F rules", pf.Path, pf.Anchor)
	}
	return fmt.Sprintf("sudo %s -a %s -f %s", pf.Path, pf.Anchor, f.file)
}

// Stuck says that the new rules may still be active although nobody confirmed them.
type Stuck struct {
	Reason  string
	Command string // to run by hand
	Repair  report.Repair
}

func (e *Stuck) Error() string {
	text := "THE ROLLBACK FAILED, the unconfirmed rules may still be active: " + e.Reason
	if e.Repair == report.RepairRestore && e.Command != "" {
		text += "\nRestore the previous rules now with:\n  " + e.Command
	}
	return text
}

// ByHand is the end of a reason that status shows.
func ByHand(command string) string { return "; restore the previous rules with: " + command }

// Recover finishes an apply whose processes were all killed. Every command that changes something
// calls it first. The result is a message for the user, empty when there was nothing to do. The error is
// a Stuck when the rollback failed, or cannot be done because the job is not readable.
func Recover(ctx context.Context, h *host.Host, client *pf.Client, state *runstate.State) (string, error) {
	job, found, err := Load(state)
	if err != nil {
		return "", &Stuck{Unusable(h, err).Error(), offCommand(h), report.RepairOff}
	}
	if !found {
		return "", nil
	}
	if Committed(h, job) {
		return "an earlier apply was confirmed but ended early", FinishCommitted(ctx, client, state, job)
	}
	const interrupted = "an earlier apply was interrupted without a confirmation"
	notes, err := Restore(ctx, h, client, state, job)
	var failed *Failed
	if errors.As(err, &failed) {
		_ = state.SetResult(runstate.Result{Time: h.Now(), Outcome: runstate.OutcomeRestoreFailed,
			Reason: "it was interrupted" + ByHand(failed.Command())})
		return "", &Stuck{interrupted + "; " + err.Error(), failed.Command(), report.RepairRestore}
	}
	if err != nil {
		return "", err
	}
	return strings.Join(append([]string{interrupted + ", its rules were rolled back"}, notes...), "; "),
		state.SetResult(runstate.Result{Time: h.Now(), Outcome: runstate.OutcomeRolledBack, Reason: "it was interrupted"})
}
