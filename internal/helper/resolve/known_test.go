// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package resolve

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jC3rny/pforte/internal/helper/store"
)

func TestWithKnown(t *testing.T) {
	then := time.Unix(1000, 0).UTC()
	old := []netip.Addr{netip.MustParseAddr("203.0.113.5")}
	known := store.Hosts{"gone1.example.com": {Addresses: old, ResolvedAt: then}, "h.example.com": {Addresses: old, ResolvedAt: then}}
	hosts, kept, errs := WithKnown(t.Context(), fake{}, []string{"gone1.example.com", "gone2.example.com", "h.example.com"}, known, time.Unix(2000, 5))
	if h := hosts["gone1.example.com"]; !h.ResolvedAt.Equal(then) || !slices.Equal(h.Addresses, old) {
		t.Errorf("not kept: %+v", h)
	}
	if h := hosts["h.example.com"]; !h.ResolvedAt.Equal(time.Unix(2000, 0)) || slices.Equal(h.Addresses, old) {
		t.Errorf("not updated: %+v", h)
	}
	if len(kept) != 1 || kept[0].Name != "gone1.example.com" || len(errs) != 1 || !strings.Contains(errs[0].Error(), "gone2.example.com") {
		t.Errorf("kept %v, errors %v", kept, errs)
	}
}

func TestAnswersGetOneForm(t *testing.T) {
	addr := netip.MustParseAddr
	got := normal([]netip.Addr{addr("2001:db8::1"), addr("::ffff:192.0.2.1"), addr("192.0.2.1")})
	if want := []netip.Addr{addr("192.0.2.1"), addr("2001:db8::1")}; !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}
