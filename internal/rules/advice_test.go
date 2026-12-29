// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"strings"
	"testing"
)

func TestAdviceFollowsTheDirection(t *testing.T) {
	const inbound, outbound = "to this machine now, for example a second ssh session", "something that must keep working"
	enabledIn, enabledOut := Rule{Direction: In}, Rule{Direction: Out}
	disabledIn := Rule{Direction: In, State: Disabled}
	for name, c := range map[string]struct {
		rules   []Rule
		in, out bool
	}{
		"inbound":               {[]Rule{enabledIn}, true, false},
		"outbound":              {[]Rule{enabledOut}, false, true},
		"both":                  {[]Rule{enabledOut, enabledIn}, true, true},
		"disabled do not count": {[]Rule{disabledIn, enabledOut}, false, true},
		"no rules":              {nil, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := Advice(Set{Rules: c.rules})
			if strings.Contains(got, inbound) != c.in || strings.Contains(got, outbound) != c.out {
				t.Errorf("got %q", got)
			}
			if !strings.HasPrefix(got, "Open a NEW connection") {
				t.Errorf("no new connection in %q", got)
			}
		})
	}
}
