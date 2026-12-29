// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package resolve

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

type fake struct{}

func (fake) LookupNetIP(ctx context.Context, _, host string) ([]netip.Addr, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("no deadline")
	}
	switch {
	case strings.HasPrefix(host, "gone"):
		return nil, errors.New("no such host")
	case strings.HasPrefix(host, "empty"):
		return nil, nil
	}
	return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
}

func TestEveryHostIsFoundOrFailed(t *testing.T) {
	hosts := []string{"gone.example.com", "empty.example.com"}
	for i := range 3 * parallel {
		hosts = append(hosts, fmt.Sprintf("h%d.example.com", i))
	}
	found, failed := Hosts(t.Context(), fake{}, hosts)
	if len(found) != 3*parallel || len(failed) != 2 {
		t.Errorf("%d found, %d failed: %v", len(found), len(failed), failed)
	}
	for _, host := range hosts[:2] {
		if failed[host] == nil {
			t.Errorf("%s has no error", host)
		}
	}
}
