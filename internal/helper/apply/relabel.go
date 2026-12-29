// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"bytes"
	"context"
	"errors"

	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/rules"
)

// relabel saves a draft that differs from the confirmed rules only in names and notes. pf knows neither, and
// loading the same rules again would only reset their counters. So nothing is loaded, and there is nothing
// to confirm: the rules in pf are the ones that the user has confirmed before. It returns false when that is
// not certain, and then the draft takes the usual way.
func relabel(ctx context.Context, h *host.Host, client *pf.Client, state *runstate.State, set rules.Set, job rollback.Job, talk talk) (bool, error) {
	confirmed, err := store.Read(h.Config())
	if err != nil || !rules.Diff(confirmed.Set, set).OnlyLabels() {
		return false, nil
	}
	next := store.Rules{Set: set, JSON: job.NewRules, Hosts: job.NewHosts}
	if !sameText(confirmed, next) || !active(ctx, client, job, confirmed) {
		return false, nil
	}
	// With the job the next command finishes or takes back what a killed process leaves behind.
	if err := rollback.Save(state, job); err != nil {
		return false, errors.Join(err, rollback.Finish(state))
	}
	if err := store.Commit(h.Config(), confirmed.Hosts, next); err != nil {
		return false, errors.Join(err, rollback.Finish(state))
	}
	talk.say("Note: only names or notes have changed, they are saved. pf stays as it is.")
	// What pf had when it was compared, not what it has now: others may have changed it since.
	if err := errors.Join(state.SetLoaded(runstate.Confirm(job.NewRules, job.Previous)), rollback.Finish(state)); err != nil {
		talk.say("Note: could not update the state: %v.", err)
	}
	_ = state.SetResult(runstate.Result{Time: h.Now(), Outcome: runstate.OutcomeConfirmed})
	return true, nil
}

// sameText compares what pf would get, with the addresses that the host names have now.
func sameText(confirmed, next store.Rules) bool {
	before, errBefore := confirmed.Render()
	after, errAfter := next.Render()
	return errBefore == nil && errAfter == nil && bytes.Equal(before, after)
}

// active reports whether pf really applies the confirmed rules, by the snapshot in the job.
func active(ctx context.Context, client *pf.Client, job rollback.Job, confirmed store.Rules) bool {
	if !job.PFEnabled || !job.HeldToken || !job.Loaded.Matches(confirmed.JSON, job.Previous) || !confirmed.SameTables(job.Previous) {
		return false
	}
	evaluated, err := client.HasAnchorPoint(ctx)
	return err == nil && evaluated
}
