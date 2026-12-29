// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package apply loads a draft so that it can never lock the user out: the rules stay only when the
// user confirms them from a connection that still works, otherwise the previous ones come back.
//
// Two processes share the work. The foreground process prepares everything, talks to the user and
// passes on the answer. The watchdog, in a session of its own, loads the rules, runs the countdown
// and saves or rolls back; it does not notice when the terminal or the foreground process goes away,
// except that nobody can confirm any more. See protocol.go for how they talk.
package apply

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/jC3rny/pforte/internal/helper/enable"
	"github.com/jC3rny/pforte/internal/helper/files"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/resolve"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/rules"
)

// Request is one call of apply.
type Request struct {
	Draft  string    // path
	SHA256 string    // hash in hex that the draft must have, empty for any
	In     io.Reader // the answer of the user, only what comes after the question
	Out    io.Writer
	Format Format
}

// Unconfirmed says that the previous rules are active again.
type Unconfirmed struct{ Reason string }

func (e *Unconfirmed) Error() string {
	return "rolled back, the previous rules are active again: " + e.Reason
}

// Run applies the draft. An error before the watchdog starts means that the draft was not loaded. An
// earlier apply may have been rolled back all the same, and after a rollback.Stuck its rules may still be
// active.
func Run(ctx context.Context, h *host.Host, req Request) error {
	talk := talk{req.Out, req.Format}
	err := run(ctx, h, req, talk)
	var stuck *rollback.Stuck
	if errors.As(err, &stuck) {
		talk.stuck(stuck)
	}
	return err
}

func run(ctx context.Context, h *host.Host, req Request, talk talk) error {
	// A terminal that is gone must not end this process while it is needed for the rollback.
	signal.Ignore(syscall.SIGPIPE)
	set, err := readDraft(h, req)
	if err != nil {
		return err
	}
	// Done again before the question. Here it is a test, as long as nothing is loaded.
	if err := discardInput(req.In); err != nil {
		return fmt.Errorf("an answer could not be read, nothing was changed: %w", err)
	}
	for _, warning := range rules.Warnings(set) {
		talk.say("Warning: %s", warning)
	}
	state, err := runstate.Lock(h)
	if err != nil {
		return err
	}
	// Released when this function returns and the watchdog has ended.
	defer func() { _ = state.Close() }()
	client := h.PF.Inheriting(state.LockFile())
	message, err := rollback.Recover(ctx, h, client, state)
	if err != nil {
		return err
	}
	if message != "" {
		talk.say("Note: %s.", message)
	}
	job, err := prepare(ctx, h, client, state, set, talk)
	if err != nil {
		return err
	}
	if message == "" { // nothing was left to recover
		if done, err := relabel(ctx, h, client, state, set, job, talk); done || err != nil {
			return err
		}
	}
	// From the moment the job is saved these end the apply in an orderly way.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	defer signal.Stop(signals)
	if err := rollback.Save(state, job); err != nil {
		return errors.Join(err, rollback.Finish(state))
	}
	dog, err := startWatchdog(h, state.LockFile())
	if err != nil {
		return errors.Join(fmt.Errorf("cannot start the watchdog, the draft was not loaded: %w", err), rollback.Finish(state))
	}
	f := &foreground{h: h, pf: client, state: state, job: job, dog: dog, in: req.In, talk: talk, advice: rules.Advice(set)}
	return f.run(ctx, signals)
}

func readDraft(h *host.Host, req Request) (rules.Set, error) {
	data, err := files.Read(req.Draft, append([]uint32{h.Owner}, h.Caller...), rules.MaxFileBytes)
	if err != nil {
		return rules.Set{}, fmt.Errorf("cannot use the draft: %w", err)
	}
	if req.SHA256 != "" && subtle.ConstantTimeCompare([]byte(strings.ToLower(req.SHA256)), []byte(runstate.Hash(data))) != 1 {
		return rules.Set{}, errors.New("the draft is not the one that was reviewed: its SHA-256 differs, nothing was changed")
	}
	set, err := rules.Decode(data)
	if err != nil {
		return rules.Set{}, fmt.Errorf("the draft is not valid:\n%w", err)
	}
	return set, nil
}

// prepare does everything that can fail before anything is changed.
func prepare(ctx context.Context, h *host.Host, client *pf.Client, state *runstate.State, set rules.Set, talk talk) (rollback.Job, error) {
	var job rollback.Job
	confirmed, err := store.Read(h.Config())
	if err != nil && !errors.Is(err, store.ErrNone) {
		// A damaged file must not prevent the apply that replaces it.
		talk.say("Warning: the confirmed rules cannot be read and will be replaced: %v", err)
	}
	hosts, kept, errs := resolve.WithKnown(ctx, h.Resolver, set.Hosts(), confirmed.Hosts, h.Now())
	if len(errs) > 0 {
		return job, errors.Join(errs...)
	}
	for _, host := range kept {
		talk.say("Warning: %s", host)
	}
	next, err := store.New(set, hosts)
	if err != nil {
		return job, err
	}
	text, err := next.Render()
	if err != nil {
		return job, err
	}
	if err := client.Check(ctx, text); err != nil {
		return job, fmt.Errorf("pf does not accept the rules: %w", err)
	}
	// Now, so that a place that cannot be used is noticed before the load and not at the confirmation.
	if err := h.Config().Create(0o755); err != nil {
		return job, err
	}
	job.NewRules, job.NewHosts = next.JSON, next.Hosts
	if job.ConfirmedID, err = store.ID(h.Config()); err != nil {
		return job, err
	}
	return job, snapshot(ctx, client, state, &job, talk)
}

// snapshot records what a rollback has to bring back: the live state, not the confirmed rules.
func snapshot(ctx context.Context, client *pf.Client, state *runstate.State, job *rollback.Job, talk talk) (err error) {
	if job.Previous, err = client.Live(ctx); err != nil {
		return fmt.Errorf("cannot read the loaded rules, so they could not be restored: %w", err)
	}
	if !job.Previous.Empty() {
		if err := client.Check(ctx, job.Previous.Text()); err != nil {
			return fmt.Errorf("the loaded rules could not be restored, run \"pfortectl off\" first: %w", err)
		}
	}
	if job.PFEnabled, err = client.Enabled(ctx); err != nil {
		return err
	}
	if job.HeldToken, err = enable.Held(ctx, client, state); err != nil {
		return err
	}
	if job.Loaded, err = state.Loaded(); err != nil {
		job.Loaded = runstate.Loaded{} // only used to tell what is loaded, never what to restore
	}
	if present, err := client.HasAnchorPoint(ctx); err == nil && !present {
		talk.alert("Warning: the main pf ruleset does not evaluate com.apple/*, so these rules will have no effect. " +
			"Another program may have replaced it.")
	}
	return nil
}
