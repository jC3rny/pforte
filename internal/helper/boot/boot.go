// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package boot loads the confirmed rules, at startup or on request. It reads only /etc/pforte, never a
// draft, and needs no network.
package boot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jC3rny/pforte/internal/helper/enable"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
)

// Occasion is why the rules are loaded.
type Occasion uint8

const (
	// Requested by the user: always load.
	Requested Occasion = iota
	// Startup by launchd: only if nothing was loaded or switched off since the restart. launchd also
	// starts the daemon when install registers it, and then a running firewall must not change.
	Startup
)

const pollPause = 500 * time.Millisecond

// Run loads the confirmed rules and enables pf. Without confirmed rules it does nothing.
func Run(ctx context.Context, h *host.Host, occasion Occasion, out io.Writer) error {
	state, err := runstate.Lock(h)
	if err != nil {
		return err
	}
	defer func() { _ = state.Close() }()
	client := h.PF.Inheriting(state.LockFile())
	message, err := rollback.Recover(ctx, h, client, state)
	if err != nil {
		return err
	}
	if message != "" {
		_, _ = fmt.Fprintf(out, "Note: %s.\n", message)
	}
	confirmed, err := store.Read(h.Config())
	if errors.Is(err, store.ErrNone) {
		_, _ = fmt.Fprintln(out, "There are no confirmed rules, nothing to load.")
		return nil
	}
	if err != nil {
		return err
	}
	loaded, err := state.Loaded()
	if err != nil {
		return err
	}
	if occasion == Startup && loaded.Content != "" {
		_, _ = fmt.Fprintln(out, "The rules were already loaded or switched off since the last restart, nothing changed.")
		return nil
	}
	return load(ctx, h, client, state, confirmed, out)
}

func load(ctx context.Context, h *host.Host, client *pf.Client, state *runstate.State, confirmed store.Rules, out io.Writer) error {
	text, err := confirmed.Render()
	if err != nil {
		return err
	}
	// Waited for before loading, but loaded in any case: the rules take effect as soon as the main
	// ruleset is there.
	missing := waitForAnchorPoint(ctx, h, client)
	if err := client.Load(ctx, text); err != nil {
		return err
	}
	if err := enable.Take(ctx, client, state); err != nil {
		return fmt.Errorf("the rules are loaded, but pf could not be enabled: %w", err)
	}
	live, err := client.Live(ctx)
	if err == nil {
		err = live.Shows(text)
	}
	if err == nil {
		err = state.SetLoaded(runstate.Confirm(confirmed.JSON, live))
	}
	if err := errors.Join(missing, err, store.Repair(h.Config(), confirmed)); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "The confirmed rules are loaded.")
	return nil
}

func waitForAnchorPoint(ctx context.Context, h *host.Host, client *pf.Client) error {
	for end := time.Now().Add(h.Timing.BootWait); ; {
		present, err := client.HasAnchorPoint(ctx)
		if present {
			return nil
		}
		if !time.Now().Before(end) {
			return errors.Join(errors.New("the rules are loaded but have no effect: "+
				"the main pf ruleset does not evaluate com.apple/*"), err)
		}
		time.Sleep(min(pollPause, h.Timing.BootWait))
	}
}
