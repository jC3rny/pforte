// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package resolve looks up the addresses of the hosts in a rule set.
package resolve

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"time"
)

const (
	hostTimeout = 5 * time.Second
	parallel    = 16
)

// Resolver is the part of net.Resolver that is needed. net.DefaultResolver is the system resolver.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Hosts looks up all A and AAAA addresses of every host. A host is in exactly one of the two maps:
// it has at least one address, or it has an error. The caller decides whether a failure is fatal.
func Hosts(ctx context.Context, resolver Resolver, hosts []string) (map[string][]netip.Addr, map[string]error) {
	found := map[string][]netip.Addr{}
	failed := map[string]error{}
	var mutex sync.Mutex
	var group sync.WaitGroup
	slots := make(chan struct{}, parallel)
	for _, host := range hosts {
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, hostTimeout)
			defer cancel()
			addrs, err := resolver.LookupNetIP(ctx, "ip", host)
			if err == nil && len(addrs) == 0 {
				err = errors.New("no addresses")
			}
			mutex.Lock()
			defer mutex.Unlock()
			if err != nil {
				failed[host] = err
				return
			}
			found[host] = addrs
		})
	}
	group.Wait()
	return found, failed
}
