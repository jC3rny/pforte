// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package off takes the rules of pforte out of pf until the next restart.
package off

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jC3rny/pforte/internal/helper/enable"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/pf"
)

// Run empties the anchor and gives the reference to pf back. The confirmed rules stay on the disk.
func Run(ctx context.Context, h *host.Host, out io.Writer) error {
	state, err := runstate.Lock(h)
	if err != nil {
		return err
	}
	defer func() { _ = state.Close() }()
	client := h.PF.Inheriting(state.LockFile())
	if err := Empty(ctx, client, state); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "The rules of pforte are no longer loaded.")
	if enabled, err := client.Enabled(ctx); err == nil && enabled {
		_, _ = fmt.Fprintln(out, "pf itself stays enabled, other software uses it.")
	} else if err == nil {
		_, _ = fmt.Fprintln(out, "pf is disabled now, nothing else has asked for it.")
	}
	_, _ = fmt.Fprintf(out, "The confirmed rules in %s are kept and come back at the next restart.\n"+
		"To load them now: sudo %s boot\n", h.Paths.Config, h.Paths.Helper)
	return nil
}

// Empty does the work for off and uninstall. There is nothing to roll back to after it, so an
// interrupted apply is forgotten.
func Empty(ctx context.Context, client *pf.Client, state *runstate.State) error {
	if err := client.Flush(ctx); err != nil {
		return fmt.Errorf("the rules are still loaded: %w", err)
	}
	return errors.Join(
		state.SetLoaded(runstate.Loaded{Content: runstate.Off}),
		rollback.Finish(state),
		enable.Drop(ctx, client, state),
	)
}
