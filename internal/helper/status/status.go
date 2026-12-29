// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package status shows what pf does with the rules of pforte. It changes nothing and takes no lock, so
// it also works while an apply waits for its confirmation.
package status

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"

	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/rules"
)

// Format of the output.
type Format uint8

const (
	Text Format = iota
	JSON
)

// Run writes the status to out. Parts that cannot be read are reported in it; only when pf itself does
// not answer is there no status.
func Run(ctx context.Context, h *host.Host, format Format, out io.Writer) error {
	status, err := collect(ctx, h)
	if err != nil {
		return err
	}
	if format == JSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(status)
	}
	return writeText(out, status)
}

func collect(ctx context.Context, h *host.Host) (report.Status, error) {
	enabled, err := h.PF.Enabled(ctx)
	if err != nil {
		return report.Status{}, err
	}
	status := report.Status{
		Version: report.Version, Time: h.Now(), PF: report.PF{Enabled: enabled}, Loaded: report.LoadedUnknown,
		// Empty lists instead of null make the document easier to read for others.
		Rules: []report.Rule{}, Hosts: []report.Host{}, OtherAnchors: []report.Anchor{}, Problems: []string{},
	}
	problem := func(err error) bool {
		if err != nil {
			status.Problems = append(status.Problems, err.Error())
		}
		return err != nil
	}
	status.PF.AnchorPoint, err = h.PF.HasAnchorPoint(ctx)
	problem(err)
	var loaded runstate.Loaded
	var waiting rules.Set
	if state := runstate.Peek(h); state != nil {
		loaded, err = state.Loaded()
		problem(err)
		waiting, err = addRuntime(ctx, h, state, &status)
		problem(err)
	}
	confirmed, err := store.Read(h.Config())
	status.HasConfirmed = !errors.Is(err, store.ErrNone)
	if status.HasConfirmed && !problem(err) {
		for _, name := range confirmed.Set.Hosts() {
			known := confirmed.Hosts[name]
			status.Hosts = append(status.Hosts, report.Host{Name: name, Addresses: known.Addresses, ResolvedAt: known.ResolvedAt})
		}
	}
	live, err := h.PF.Live(ctx)
	if !problem(err) {
		status.Loaded = compare(live, loaded, confirmed)
		status.SwitchedOff = live.Empty() && loaded.Content == runstate.Off
	}
	if !live.Empty() {
		counters, err := h.PF.Counters(ctx)
		problem(err)
		status.Rules = append(status.Rules, counted(counters, slices.Concat(waiting.Rules, confirmed.Set.Rules))...)
	}
	others, err := h.PF.Others(ctx)
	problem(err)
	for _, other := range others {
		anchor := report.Anchor{Name: other.Name, Rules: append([]string{}, other.Rules...)}
		if other.Err != nil {
			anchor.Problem = other.Err.Error()
		}
		status.OtherAnchors = append(status.OtherAnchors, anchor)
	}
	return status, nil
}

// counted puts the counters into the order of the known rules and adds their names. pf knows only ids. What
// is loaded without being known comes last.
func counted(counters map[string]pf.Counters, known []rules.Rule) []report.Rule {
	var out []report.Rule
	add := func(id, name string) {
		c, ok := counters[id]
		if !ok || slices.ContainsFunc(out, func(r report.Rule) bool { return r.ID == id }) {
			return
		}
		out = append(out, report.Rule{ID: id, Name: name, Evaluations: c.Evaluations, Packets: c.Packets,
			Bytes: c.Bytes, PacketsIn: c.PacketsIn, BytesIn: c.BytesIn, PacketsOut: c.PacketsOut, BytesOut: c.BytesOut})
	}
	for _, r := range known {
		add(r.ID.String(), r.Name.String())
	}
	for _, id := range slices.Sorted(maps.Keys(counters)) {
		add(id, "")
	}
	return out
}

// addRuntime adds what is remembered since the last restart. It returns the rules of an apply that waits for
// its confirmation, because those are the loaded ones.
func addRuntime(ctx context.Context, h *host.Host, state *runstate.State, status *report.Status) (rules.Set, error) {
	job, pending, jobErr := rollback.Load(state)
	status.ApplyPending = pending
	if jobErr != nil {
		jobErr = rollback.Unusable(h, jobErr)
	}
	last, resultErr := state.Result()
	if last.Outcome != "" {
		status.LastApply = &report.Apply{Time: last.Time, Outcome: report.Outcome(last.Outcome), Reason: last.Reason}
	}
	token, held, tokenErr := state.Token()
	if held {
		status.PF.HoldsReference, tokenErr = h.PF.Holds(ctx, token)
	}
	waiting, _ := rules.Decode(job.NewRules) // empty without a job, and only the names would be missing
	return waiting, errors.Join(jobErr, resultErr, tokenErr)
}

func compare(live pf.Live, loaded runstate.Loaded, confirmed store.Rules) report.Loaded {
	switch {
	case loaded.Matches(confirmed.JSON, live) && confirmed.SameTables(live):
		return report.LoadedConfirmed // also when all confirmed rules are disabled
	case live.Empty():
		return report.LoadedNothing
	default:
		return report.LoadedDifferent
	}
}
