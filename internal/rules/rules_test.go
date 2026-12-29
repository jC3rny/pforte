// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// checkParse feeds a Parse function good values, given with their canonical form, and bad ones, given
// with a part of the expected message.
func checkParse[T fmt.Stringer](t *testing.T, parse func(string) (T, error), good, bad map[string]string) {
	t.Helper()
	for input, want := range good {
		if got, err := parse(input); err != nil || got.String() != want {
			t.Errorf("%q: got %q, %v, want %q", input, got, err, want)
		}
	}
	for input, want := range bad {
		if got, err := parse(input); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.40q: got %q, %v, want an error with %q", input, got, err, want)
		}
	}
}

func TestParseID(t *testing.T) {
	longest := strings.Repeat("a", MaxIDLength)
	checkParse(t, ParseID,
		map[string]string{"a": "a", "0-x-": "0-x-", longest: longest},
		map[string]string{"": "empty", longest + "a": "at most 29", "-a": "not start with -", "A": "a-z", "a_b": "a-z", "a b": "a-z"})
}

func TestParseInterface(t *testing.T) {
	checkParse(t, ParseInterface,
		map[string]string{"any": "any", "en0": "en0", "utun12": "utun12", "utun12345678901": "utun12345678901"},
		map[string]string{"": "empty", "utun123456789012": "at most 15", "en": "such as en0", "0en0": "such as en0",
			"EN0": "such as en0", "en0:0": "such as en0", "en 0": "such as en0", "inet6": "such as en0", "all": "such as en0"})
}

func TestParseNote(t *testing.T) {
	longest := strings.Repeat("ž", MaxNoteLength)
	checkParse(t, ParseNote,
		map[string]string{"": "", `any "text" <here>; $nr`: `any "text" <here>; $nr`, longest: longest},
		map[string]string{longest + "a": "at most 200", "a\nb": "printable", "\x1b[0m": "printable", "\u202e": "printable",
			"\u200b": "printable", "\ufffd": "printable", "\xff": "printable"})
}

func TestParseTarget(t *testing.T) {
	label := strings.Repeat("a", 63)
	longest := strings.Repeat(label+".", 3) + strings.Repeat("a", 61)
	checkParse(t, ParseTarget,
		map[string]string{
			"192.0.2.1": "192.0.2.1", "192.0.2.1/32": "192.0.2.1", "192.0.2.0/24": "192.0.2.0/24",
			"2001:DB8:0::1": "2001:db8::1", "2001:db8::/32": "2001:db8::/32", "2001:db8::1/128": "2001:db8::1",
			"Host.Example.COM": "host.example.com", "nas": "nas", "1.example": "1.example", "xn--bcher-kva.example": "xn--bcher-kva.example",
			longest: longest,
		},
		map[string]string{
			"": "empty", "any": "stands alone",
			"192.0.2.300": "IPv4 address", "192.0.2": "IPv4 address", "1": "IPv4 address", "0x7f.1": "IPv4 address",
			"127.0x1": "IPv4 address", "0x": "IPv4 address", "192.0.2.01": "IPv4 address",
			"2001:db8::g": "IPv6 address", "192.0.2.1:80": "IPv6 address", "fe80::1%en0": "zone", "fe80::%en0/64": "zone",
			"::ffff:192.0.2.1": "IPv4-mapped", "::ffff:192.0.2.0/120": "IPv4-mapped",
			"192.0.2.0/33": "address/bits", "192.0.2.0/": "address/bits", "example.com/24": "address/bits", "192.0.2.0/024": "address/bits",
			"192.0.2.5/24": "the network is 192.0.2.0/24", "2001:db8::1/64": "the network is 2001:db8::/64",
			"0.0.0.0/0": `use "any"`, "::/0": `use "any"`,
			longest + "a": "at most 253", label + "a.example": "1 to 63", "a..example": "1 to 63", "example.com.": "1 to 63",
			"-a.example": "host name", "a-.example": "host name", "a_b.example": "host name", "caf\u00e9.example": "host name",
			"*.example.com": "host name",
		})
}

func TestTargetIsEitherNetworkOrHost(t *testing.T) {
	for input, wantHost := range map[string]bool{"192.0.2.1": false, "host.example.com": true} {
		target, err := ParseTarget(input)
		if err != nil {
			t.Fatal(err)
		}
		_, isPrefix := target.Prefix()
		_, isHost := target.Host()
		if isHost != wantHost || isPrefix == wantHost {
			t.Errorf("%s: prefix %v, host %v", input, isPrefix, isHost)
		}
	}
}

func TestParsePortRange(t *testing.T) {
	checkParse(t, ParsePortRange,
		map[string]string{"1": "1", "65535": "65535", "8000-8010": "8000-8010", "80-80": "80"},
		map[string]string{"": "1 to 65535", "0": "1 to 65535", "65536": "1 to 65535", "+1": "1 to 65535", "080": "1 to 65535",
			"http": "1 to 65535", "1-": "1 to 65535", "-1": "1 to 65535", "1-2-3": "1 to 65535", "8000:8010": "1 to 65535",
			" 1": "1 to 65535", "2-1": "lower port"})
}

func TestParseEnums(t *testing.T) {
	checkParse(t, ParseDirection, map[string]string{"in": "in", "out": "out"}, map[string]string{"": "in, out", "IN": "in, out"})
	checkParse(t, ParseAction, map[string]string{"pass": "pass", "block": "block"}, map[string]string{"drop": "pass, block"})
	checkParse(t, ParseState, map[string]string{"enabled": "enabled", "disabled": "disabled"}, map[string]string{"on": "enabled, disabled"})
	checkParse(t, ParseProtocol, map[string]string{"any": "any", "tcp": "tcp", "udp": "udp", "icmp": "icmp"}, map[string]string{"icmp6": "any, tcp, udp, icmp"})
	checkParse(t, ParseLog, map[string]string{"on": "on", "off": "off"}, map[string]string{"yes": "off, on"})
}

func TestFormLists(t *testing.T) {
	for input, want := range map[string]string{
		"any": "any", "192.0.2.1": "192.0.2.1", " 192.0.2.1,,example.com  2001:db8::1 ": "192.0.2.1, example.com, 2001:db8::1",
	} {
		if list, err := ParseRemote(input); err != nil || FormatRemote(list) != want {
			t.Errorf("remote %q: got %v, %v", input, list, err)
		}
	}
	for input, want := range map[string]string{"all": "all", "443,8000-8010": "443, 8000-8010"} {
		if list, err := ParsePorts(input); err != nil || FormatPorts(list) != want {
			t.Errorf("ports %q: got %v, %v", input, list, err)
		}
	}
	for input, want := range map[string]string{
		"": "must not be empty", " , ": "must not be empty", "192.0.2.1, any": "entry 2", "192.0.2.1\nexample.com": "entry 1",
		strings.Repeat("192.0.2.1,", MaxRemotes+1): "at most 256",
	} {
		if _, err := ParseRemote(input); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("remote %.40q: got %v, want %q", input, err, want)
		}
	}
	for input, want := range map[string]string{"": "must not be empty", "443, 0": "entry 2", strings.Repeat("1,", MaxPorts+1): "at most 32"} {
		if _, err := ParsePorts(input); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ports %.40q: got %v, want %q", input, err, want)
		}
	}
}

func TestCheckRule(t *testing.T) {
	valid := Rule{ID: ID{"a"}, Direction: In, Action: Block}
	if err := CheckRule(valid); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(*Rule){
		"id: is required":                    func(r *Rule) { r.ID = ID{} },
		"direction: is required":             func(r *Rule) { r.Direction = 0 },
		"action: is required":                func(r *Rule) { r.Action = 0 },
		"state: has an unknown value":        func(r *Rule) { r.State = 9 },
		"protocol: has an unknown value":     func(r *Rule) { r.Protocol = 9 },
		"log: has an unknown value":          func(r *Rule) { r.Log = 9 },
		"remote, entry 1: is empty":          func(r *Rule) { r.Remote = []Target{{}} },
		"remote: must have at most":          func(r *Rule) { r.Remote = slices.Repeat([]Target{{host: "a"}}, MaxRemotes+1) },
		"ports, entry 1: is empty":           func(r *Rule) { r.Protocol, r.Ports = TCP, []PortRange{{}} },
		"ports: must have at most":           func(r *Rule) { r.Protocol, r.Ports = TCP, slices.Repeat([]PortRange{{1, 1}}, MaxPorts+1) },
		"ports: are only possible with prot": func(r *Rule) { r.Ports = []PortRange{{1, 1}} },
	} {
		r := valid
		change(&r)
		if err := CheckRule(r); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

func TestValidateChecksTheWholeSet(t *testing.T) {
	a := Rule{ID: ID{"a"}, Direction: In, Action: Block}
	if err := Validate(Set{Rules: []Rule{a}}); err != nil {
		t.Error(err)
	}
	if err := Validate(Set{Rules: []Rule{a, a}}); err == nil || err.Error() != "rule 2 (a), id: is already used by rule 1" {
		t.Errorf("duplicate: %v", err)
	}
	if err := Validate(Set{Rules: make([]Rule, MaxRules+1)}); err == nil || err.Error() != "rules: must have at most 256 rules" {
		t.Errorf("too many: %v", err)
	}
}

func TestHostsAreThoseOfEnabledRules(t *testing.T) {
	set := mustDecode(t, file(
		rule("a", `, "remote": ["b.example.com", "192.0.2.1", "a.example.com"]`),
		rule("b", `, "remote": ["B.example.com"]`),
		rule("c", `, "state": "disabled", "remote": ["c.example.com"]`)))
	if got := set.Hosts(); !slices.Equal(got, []string{"a.example.com", "b.example.com"}) {
		t.Errorf("got %v", got)
	}
}

func TestDiff(t *testing.T) {
	set := func(ids string) Set {
		var s Set
		for _, id := range strings.Fields(ids) {
			id, changed := strings.CutSuffix(id, "*")
			r := Rule{ID: ID{id}, Direction: In, Action: Block}
			if changed {
				r.Action, r.Note = Pass, Note{"new"}
			}
			s.Rules = append(s.Rules, r)
		}
		return s
	}
	names := func(list []Rule) (out string) {
		for _, r := range list {
			out += r.ID.String()
		}
		return out
	}
	for _, c := range []struct {
		name, before, after, added, removed, changed string
		moved                                        []Move
	}{
		{"same", "a b", "a b", "", "", "", nil},
		{"both empty", "", "", "", "", "", nil},
		{"added in front moves nothing", "a b", "x a b", "x", "", "", nil},
		{"removed moves nothing", "a b c", "b c", "", "a", "", nil},
		{"changed", "a b", "a b*", "", "", "b", nil},
		{"one rule to the end", "a b c d", "b c d a", "", "", "", []Move{{ID{"a"}, 0, 3}}},
		{"one rule to the front", "a b c d", "d a b c", "", "", "", []Move{{ID{"d"}, 3, 0}}},
		{"all at once", "a b c d", "x c b* a", "x", "d", "b", []Move{{ID{"b"}, 1, 2}, {ID{"a"}, 0, 3}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := Diff(set(c.before), set(c.after))
			var changed string
			for _, change := range d.Changed {
				changed += change.After.ID.String()
				if !slices.Equal(change.Fields, []Field{FieldAction, FieldNote}) || change.Before.Action != Block {
					t.Errorf("change %+v", change)
				}
			}
			if names(d.Added) != c.added || names(d.Removed) != c.removed || changed != c.changed ||
				len(d.Moved)+len(c.moved) > 0 && !reflect.DeepEqual(d.Moved, c.moved) {
				t.Errorf("got %+v", d)
			}
			if d.Empty() != (c.before == c.after) {
				t.Errorf("Empty is %v", d.Empty())
			}
		})
	}
}

// Every field of the model takes part in the comparison, also one that is added later.
func TestDiffSeesEveryField(t *testing.T) {
	full := Rule{ID{"b"}, Name{"N"}, Out, Pass, Disabled, TCP, []Target{{host: "a"}}, []PortRange{{1, 1}}, Interface{"en0"}, LogOn, Note{"n"}}
	fields := changedFields(Rule{}, full)
	if want := reflect.TypeFor[Rule]().NumField(); len(fields) != want || len(fieldReaders) != want {
		t.Errorf("%d fields compared, %d read, the model has %d", len(fields), len(fieldReaders), want)
	}
	if !slices.Equal(fields, RuleFields()) {
		t.Errorf("RuleFields has %v, the model %v", RuleFields(), fields)
	}
}
