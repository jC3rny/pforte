// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package enable keeps at most one reference to pf for pforte. macOS counts who needs pf and
// switches it off with the last reference, so pforte never uses the plain on and off of pfctl.
package enable

import (
	"context"
	"errors"

	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/pf"
)

// Held reports whether pforte has a reference that pf still counts. A token that pf no longer knows
// is forgotten.
func Held(ctx context.Context, client *pf.Client, state *runstate.State) (bool, error) {
	token, ok, err := state.Token()
	if err != nil {
		return false, errors.Join(err, state.ClearToken())
	}
	if !ok {
		return false, nil
	}
	held, err := client.Holds(ctx, token)
	if err != nil || held {
		return held, err
	}
	return false, state.ClearToken()
}

// Take makes sure that pf is enabled and pforte has a reference.
func Take(ctx context.Context, client *pf.Client, state *runstate.State) error {
	if held, err := Held(ctx, client, state); err != nil || held {
		return err
	}
	token, err := client.Enable(ctx)
	if err != nil {
		return err
	}
	if err := state.SetToken(token); err != nil {
		return errors.Join(err, client.Release(ctx, token))
	}
	return nil
}

// Drop gives the reference of pforte back, if there is one. The token is kept when that fails, so
// that it can be tried again.
func Drop(ctx context.Context, client *pf.Client, state *runstate.State) error {
	token, ok, err := state.Token()
	if err != nil || !ok {
		return err
	}
	if err := client.Release(ctx, token); err != nil {
		return err
	}
	return state.ClearToken()
}
