// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package render

import (
	"bytes"
	"flag"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jC3rny/pforte/internal/rules"
)

var update = flag.Bool("update", false, "rewrite the golden files (make golden)")

// resolved is deliberately unsorted, with a duplicate and an IPv6-mapped IPv4 address.
var resolved = Addresses{
	"dual.example.com": addrs("2001:db8::20", "::ffff:203.0.113.20", "203.0.113.10", "2001:db8::10", "203.0.113.10"),
	"v4.example.com":   addrs("203.0.113.4"),
	"v6.example.com":   addrs("2001:db8::6"),
}

func addrs(texts ...string) []netip.Addr {
	var list []netip.Addr
	for _, text := range texts {
		list = append(list, netip.MustParseAddr(text))
	}
	return list
}

func decode(t *testing.T, ruleJSON string) rules.Set {
	t.Helper()
	set, err := rules.Decode([]byte(`{"version": 1, "rules": [` + ruleJSON + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// The .conf files are also what `pfctl -n` checks on macOS.
func TestGolden(t *testing.T) {
	samples, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = samples.Close() })
	drafts, err := fs.Glob(samples.FS(), "*.json")
	if err != nil || len(drafts) == 0 {
		t.Fatalf("no samples found: %v", err)
	}
	for _, draft := range drafts {
		name := strings.TrimSuffix(draft, ".json")
		t.Run(name, func(t *testing.T) {
			data, err := samples.ReadFile(draft)
			if err != nil {
				t.Fatal(err)
			}
			set, err := rules.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Ruleset(set, resolved)
			if err != nil {
				t.Fatal(err)
			}
			golden := name + ".conf"
			if *update {
				if err := samples.WriteFile(golden, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := samples.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("rendered:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestOrderOfRulesIsKept(t *testing.T) {
	set := decode(t, `{"id":"z","direction":"in","action":"pass"},{"id":"a","direction":"in","action":"block"}`)
	got, err := Ruleset(set, nil)
	if err != nil {
		t.Fatal(err)
	}
	if z, a := bytes.Index(got, []byte(`"z"`)), bytes.Index(got, []byte(`"a"`)); z < 0 || a < z {
		t.Errorf("order changed:\n%s", got)
	}
}

func TestAnnotated(t *testing.T) {
	set := decode(t, `{"id":"off","name":"Off","direction":"in","action":"block","state":"disabled"},
		{"id":"a","name":"Ping \\ \"všem\"","direction":"in","action":"pass","protocol":"icmp"},{"id":"b","direction":"in","action":"block"}`)
	got, err := Annotated(set, nil)
	want := header + `# rule 2 "Ping \\ \"všem\""
pass in quick inet proto icmp from any to any label "a"
pass in quick inet6 proto icmp6 from any to any label "a"
block in quick from any to any label "b"
`
	if err != nil || string(got) != want {
		t.Errorf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

func TestEveryUnresolvedHostIsReported(t *testing.T) {
	set := decode(t, `{"id":"a","direction":"in","action":"block","remote":["one.example.com","v4.example.com"]},
		{"id":"b","direction":"in","action":"block","remote":["two.example.com"]}`)
	got, err := Ruleset(set, resolved)
	if err == nil || got != nil {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, want := range []string{"rule a: no address known for host one.example.com", "rule b: no address known for host two.example.com"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

func TestUnusableResolvedAddressIsRejected(t *testing.T) {
	set := decode(t, `{"id":"a","direction":"in","action":"block","remote":["h.example.com"]}`)
	for name, addr := range map[string]netip.Addr{"zone": netip.MustParseAddr("fe80::1%en0"), "zero": {}} {
		if _, err := Ruleset(set, Addresses{"h.example.com": {addr}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInvalidSetIsRejected(t *testing.T) {
	if got, err := Ruleset(rules.Set{Rules: []rules.Rule{{}}}, nil); err == nil || got != nil {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestTableEntriesAreSortedAndUnique(t *testing.T) {
	set := decode(t, `{"id":"a","direction":"in","action":"block",
		"remote":["2001:db8::/32","dual.example.com","192.0.2.0/24","192.0.2.0/25","203.0.113.10/32"]}`)
	got, err := TableEntries(set.Rules[0], resolved)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"192.0.2.0/24", "192.0.2.0/25", "203.0.113.10", "203.0.113.20", "2001:db8::/32", "2001:db8::10", "2001:db8::20"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestAnyRemoteHasNoTable(t *testing.T) {
	set := decode(t, `{"id":"a","direction":"in","action":"block"}`)
	if got, err := TableEntries(set.Rules[0], nil); err != nil || got != nil {
		t.Errorf("got %v, %v", got, err)
	}
}
