// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package resolve

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/jC3rny/pforte/internal/helper/store"
)

// Kept is a host that did not resolve and keeps its last known addresses.
type Kept struct {
	Name  string
	Since time.Time // when the addresses were resolved
	Err   error
}

func (k Kept) String() string {
	return fmt.Sprintf("%s does not resolve (%q), its addresses from %s are kept",
		k.Name, k.Err.Error(), k.Since.Local().Format("2006-01-02 15:04"))
}

// WithKnown resolves names and falls back to the known addresses. A name that has neither is in the
// returned errors and missing from the hosts.
func WithKnown(ctx context.Context, resolver Resolver, names []string, known store.Hosts, now time.Time) (store.Hosts, []Kept, []error) {
	found, failed := Hosts(ctx, resolver, names)
	hosts := store.Hosts{}
	var kept []Kept
	var errs []error
	for _, name := range names {
		if addrs, ok := found[name]; ok {
			hosts[name] = store.Host{Addresses: normal(addrs), ResolvedAt: now.UTC().Truncate(time.Second)}
			continue
		}
		last, ok := known[name]
		if !ok || len(last.Addresses) == 0 {
			errs = append(errs, fmt.Errorf("host %s does not resolve: %q", name, failed[name].Error()))
			continue
		}
		hosts[name] = last
		kept = append(kept, Kept{name, last.ResolvedAt, failed[name]})
	}
	return hosts, kept, errs
}

// normal gives equal answers the same form: resolvers change the order and may map IPv4 addresses.
func normal(addrs []netip.Addr) []netip.Addr {
	list := make([]netip.Addr, len(addrs))
	for i, addr := range addrs {
		list[i] = addr.Unmap()
	}
	slices.SortFunc(list, netip.Addr.Compare)
	return slices.Compact(list)
}
