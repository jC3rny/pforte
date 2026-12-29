// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/render"
	"github.com/jC3rny/pforte/internal/rules"
)

func set(t *testing.T, texts ...string) rules.Set {
	t.Helper()
	set, err := rules.Decode([]byte(`{"version":1,"rules":[` + strings.Join(texts, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func from(text string) pf.Kill { return must(pf.KillFrom(netip.MustParsePrefix(text))) }
func to(text string) pf.Kill   { return must(pf.KillTo(netip.MustParsePrefix(text))) }

func must(kill pf.Kill, err error) pf.Kill {
	if err != nil {
		panic(err)
	}
	return kill
}

func TestSelectKills(t *testing.T) {
	const (
		in       = `{"id":"a","direction":"in","action":"block","remote":["192.0.2.0/24","2001:db8::/32"]}`
		out      = `{"id":"a","direction":"out","action":"block","remote":["192.0.2.0/24","2001:db8::/32"]}`
		allowIn  = `{"id":"p","direction":"in","action":"pass","protocol":"udp"}`
		allowOut = `{"id":"p","direction":"out","action":"pass","protocol":"udp"}`
		disabled = `,"state":"disabled"}`
	)
	with := func(rule, more string) string { return strings.TrimSuffix(rule, "}") + "," + more + "}" }
	off := func(rule string) string { return strings.TrimSuffix(rule, "}") + disabled }
	killIn := []pf.Kill{from("192.0.2.0/24"), from("2001:db8::/32")}
	killOut := []pf.Kill{to("192.0.2.0/24"), to("2001:db8::/32")}
	const host = `{"id":"a","direction":"out","action":"block","remote":["h.example.com"]}`
	const allowed = `{"id":"a","direction":"out","action":"pass","remote":["h.example.com"]}`
	both := []netip.Addr{netip.MustParseAddr("192.0.2.9"), netip.MustParseAddr("2001:db8::9")}
	for name, c := range map[string]struct {
		before, after []string
		kills         []pf.Kill
		open          []string
	}{
		"new in":                       {nil, []string{in}, killIn, nil},
		"new out":                      {nil, []string{out}, killOut, nil},
		"host name":                    {nil, []string{`{"id":"a","direction":"out","action":"block","remote":["h.example.com"]}`}, []pf.Kill{to("192.0.2.9/32"), to("2001:db8::9/128")}, nil},
		"unchanged":                    {[]string{in}, []string{in}, nil, nil},
		"only the note and the log":    {[]string{in}, []string{with(in, `"note":"x","log":"on"`)}, nil, nil},
		"only the name":                {[]string{with(in, `"name":"x"`)}, []string{with(in, `"name":"y"`)}, nil, nil},
		"open, with a name":            {nil, []string{with(in, `"name":"SSH","protocol":"tcp"`)}, nil, []string{`"SSH"`}},
		"other direction":              {[]string{in}, []string{out}, killOut, nil},
		"enabled now":                  {[]string{off(in)}, []string{in}, killIn, nil},
		"disabled":                     {nil, []string{off(in)}, nil, nil},
		"was a pass rule":              {[]string{strings.Replace(in, "block", "pass", 1)}, []string{in}, killIn, nil},
		"pass rule":                    {nil, []string{allowIn}, nil, nil},
		"one protocol":                 {nil, []string{with(in, `"protocol":"tcp"`)}, nil, []string{"a"}},
		"one port":                     {nil, []string{with(in, `"protocol":"tcp","ports":["22"]`)}, nil, []string{"a"}},
		"one interface":                {nil, []string{with(in, `"interface":"en0"`)}, nil, []string{"a"}},
		"any remote":                   {nil, []string{`{"id":"a","direction":"in","action":"block"}`}, nil, []string{"a"}},
		"pass before, same direction":  {nil, []string{allowIn, in}, nil, []string{"a"}},
		"pass before, other direction": {nil, []string{allowOut, in}, killIn, nil},
		"pass before, disabled":        {nil, []string{off(allowIn), in}, killIn, nil},
		"pass after":                   {nil, []string{in, allowIn}, killIn, nil},
		"moved before the pass":        {[]string{allowIn, in}, []string{in, allowIn}, killIn, nil},
		"pass removed":                 {[]string{allowIn, in}, []string{in}, killIn, nil},
		"moved behind the pass":        {[]string{in, allowIn}, []string{allowIn, in}, nil, nil},
		"new address":                  {[]string{host}, []string{host}, nil, []string{"a"}},
		"new address, no longer sole":  {[]string{host, allowOut}, []string{allowOut, host}, nil, []string{"a"}},
		"new address of a pass rule":   {[]string{allowed}, []string{allowed}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			known, addresses := render.Addresses{"h.example.com": both[:1]}, render.Addresses{"h.example.com": both}
			kills, open, err := selectKills(set(t, c.before...), set(t, c.after...), known, addresses)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(kills, c.kills) || !slices.Equal(open, c.open) {
				t.Errorf("got %v and %v, want %v and %v", kills, open, c.kills, c.open)
			}
		})
	}
}

func TestSameAndFewerAddressesAreNotNew(t *testing.T) {
	rule := set(t, `{"id":"a","direction":"out","action":"block","remote":["h.example.com"]}`)
	one := render.Addresses{"h.example.com": {netip.MustParseAddr("192.0.2.9")}}
	two := render.Addresses{"h.example.com": {netip.MustParseAddr("192.0.2.9"), netip.MustParseAddr("2001:db8::9")}}
	for name, known := range map[string]render.Addresses{"same": one, "fewer": two} {
		if kills, open, err := selectKills(rule, rule, known, one); len(kills)+len(open) != 0 || err != nil {
			t.Errorf("%s: %v, %v, %v", name, kills, open, err)
		}
	}
}
