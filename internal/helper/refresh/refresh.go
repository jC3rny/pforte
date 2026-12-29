// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package refresh resolves the host names of the confirmed rules again and updates the tables. The
// rules themselves do not change. It never reads a draft. There is no countdown and no rollback, so it
// says which addresses came and went.
package refresh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/resolve"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/render"
	"github.com/jC3rny/pforte/internal/rules"
)

// Run updates the tables and stores the addresses. It works only while the confirmed rules are the
// loaded ones, otherwise the tables would not fit.
func Run(ctx context.Context, h *host.Host, out io.Writer) error {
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
	if err != nil {
		return err
	}
	live, err := client.Live(ctx)
	if err != nil {
		return err
	}
	loaded, err := state.Loaded()
	if err != nil {
		return err
	}
	if !loaded.Matches(confirmed.JSON, live) {
		return errors.New("the confirmed rules are not the loaded ones, load them first with: pfortectl boot")
	}
	hosts, kept, errs := resolve.WithKnown(ctx, h.Resolver, confirmed.Set.Hosts(), confirmed.Hosts, h.Now())
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	for _, host := range kept {
		_, _ = fmt.Fprintf(out, "Warning: %s\n", host)
	}
	confirmed.Hosts = hosts
	changed, err := update(ctx, client, confirmed.Set, hosts.Addresses(), live, out)
	if err != nil {
		return fmt.Errorf("not all tables are updated, try again: %w", err)
	}
	if err := store.UpdateHosts(h.Config(), confirmed); err != nil {
		return fmt.Errorf("the tables are updated, but the addresses could not be saved: %w", err)
	}
	_, _ = fmt.Fprintf(out, "%d host names resolved, %d kept, %d tables changed.\n",
		len(hosts)-len(kept), len(kept), changed)
	return nil
}

// update prints every change as soon as it is live, because nobody confirms it and nothing takes it back.
// A pfctl that failed or was killed may have done its work before, so its change is printed too.
func update(ctx context.Context, client *pf.Client, set rules.Set, addresses render.Addresses, live pf.Live, out io.Writer) (changed int, err error) {
	for _, r := range set.Rules {
		if r.State != rules.Enabled || len(r.Remote) == 0 {
			continue
		}
		entries, err := render.TableEntries(r, addresses)
		if err != nil {
			return changed, err
		}
		name := render.TableName(r.ID)
		var table pf.Table
		if i := slices.IndexFunc(live.Tables, func(t pf.Table) bool { return t.Name == name }); i >= 0 {
			table = live.Tables[i]
			if table.Same(entries) {
				continue
			}
		}
		change := fmt.Sprintf("Rule %s (%s): added %s; removed %s.", set.Label(r), hostNames(r),
			missing(entries, table.Entries), missing(table.Entries, entries))
		if err := client.ReplaceTable(ctx, name, entries); err != nil {
			_, _ = fmt.Fprintf(out, "UNCERTAIN, pfctl failed and this change may be active or not: %s\n", change)
			return changed, err
		}
		changed++
		_, _ = fmt.Fprintln(out, change)
	}
	return changed, nil
}

func hostNames(r rules.Rule) string {
	var names []string
	for _, target := range r.Remote {
		if host, ok := target.Host(); ok {
			names = append(names, host)
		}
	}
	if len(names) == 0 {
		return "no host names" // someone else has changed the table
	}
	return strings.Join(names, ", ")
}

// missing lists what is in entries but not in others.
func missing(entries, others []string) string {
	var found []string
	for _, entry := range entries {
		if !slices.Contains(others, entry) {
			found = append(found, entry)
		}
	}
	if len(found) == 0 {
		return "none"
	}
	return strings.Join(found, " ")
}
