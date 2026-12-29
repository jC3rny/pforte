// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/jC3rny/pforte/internal/helper/store"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/render"
	"github.com/jC3rny/pforte/internal/rules"
)

// killStates ends the connections that new block rules cover and returns notes about the others.
func killStates(ctx context.Context, client *pf.Client, before, after store.Rules) []string {
	kills, open, err := selectKills(before.Set, after.Set, before.Hosts.Addresses(), after.Hosts.Addresses())
	if err != nil {
		return []string{"open connections were not ended: " + err.Error()}
	}
	var notes []string
	var errs []error
	for _, kill := range kills {
		if err := client.KillStates(ctx, kill); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		notes = append(notes, fmt.Sprintf("open connections may continue, %d of %d calls failed: %v",
			len(errs), len(kills), errs[0]))
	}
	if len(open) > 0 {
		notes = append(notes, "connections that are already open may continue for these rules: "+strings.Join(open, ", "))
	}
	return notes
}

// selectKills finds the states to end after a change. pf passes packets of an open connection without
// asking the rules, and it can end connections only by address. So only a block rule that covers
// everything to or from its remote qualifies, and only if no pass rule for the same direction comes
// before it, because that one may allow a part. A rule counts when it is new, changed in what it
// matches, or covers its remote only now. open names the new and changed block rules that do not
// qualify, and the unchanged ones whose host names have new addresses: for those nothing is ended.
func selectKills(before, after rules.Set, known, addresses render.Addresses) (kills []pf.Kill, open []string, err error) {
	type earlier struct {
		rule   rules.Rule
		covers bool
	}
	previous := map[rules.ID]earlier{}
	for i, r := range before.Rules {
		previous[r.ID] = earlier{r, coversRemote(before.Rules[:i], r)}
	}
	for i, r := range after.Rules {
		if r.State != rules.Enabled || r.Action != rules.Block {
			continue
		}
		covers := coversRemote(after.Rules[:i], r)
		old, ok := previous[r.ID]
		unchanged := ok && sameMatch(old.rule, r)
		switch {
		case unchanged && (old.covers || !covers):
			if hasNewEntries(r, known, addresses) {
				open = append(open, after.Label(r))
			}
			continue
		case !covers:
			open = append(open, after.Label(r))
			continue
		}
		entries, err := render.TableEntries(r, addresses)
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range entries {
			kill, err := killFor(r.Direction, entry)
			if err != nil {
				return nil, nil, err
			}
			kills = append(kills, kill)
		}
	}
	return kills, open, nil
}

func hasNewEntries(r rules.Rule, known, addresses render.Addresses) bool {
	after, err := render.TableEntries(r, addresses)
	if err != nil {
		return false // the rules that were just loaded rendered, so this does not happen
	}
	before, err := render.TableEntries(r, known)
	return err != nil || slices.ContainsFunc(after, func(entry string) bool { return !slices.Contains(before, entry) })
}

func coversRemote(earlier []rules.Rule, r rules.Rule) bool {
	for _, e := range earlier {
		if e.State == rules.Enabled && e.Action == rules.Pass && e.Direction == r.Direction {
			return false
		}
	}
	return r.State == rules.Enabled && r.Action == rules.Block && r.Protocol == rules.AnyProtocol &&
		len(r.Ports) == 0 && r.Interface.IsAny() && len(r.Remote) > 0
}

// sameMatch compares two rules without what does not change which packets they match.
func sameMatch(a, b rules.Rule) bool {
	a.Name, a.Note, a.Log = b.Name, b.Note, b.Log
	return a.Equal(b)
}

func killFor(direction rules.Direction, entry string) (pf.Kill, error) {
	remote, err := netip.ParsePrefix(entry)
	if err != nil {
		addr, addrErr := netip.ParseAddr(entry)
		if addrErr != nil {
			return pf.Kill{}, errors.New("a table entry is not an address")
		}
		remote = netip.PrefixFrom(addr, addr.BitLen())
	}
	if direction == rules.In {
		return pf.KillFrom(remote)
	}
	return pf.KillTo(remote)
}
