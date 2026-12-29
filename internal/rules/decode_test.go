// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func file(list ...string) string {
	return `{"version": 1, "rules": [` + strings.Join(list, ",") + `]}`
}

// rule returns a valid rule with extra members, for example `, "note": "x"`.
func rule(id, extra string) string {
	return fmt.Sprintf(`{"id": %q, "direction": "in", "action": "block"%s}`, id, extra)
}

func mustDecode(t *testing.T, text string) Set {
	t.Helper()
	set, err := Decode([]byte(text))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return set
}

func TestDecodeFillsDefaults(t *testing.T) {
	set := mustDecode(t, file(rule("a", "")))
	want := Rule{ID: ID{"a"}, Direction: In, Action: Block, State: Enabled, Protocol: AnyProtocol, Log: LogOff}
	if len(set.Rules) != 1 || !set.Rules[0].Equal(want) {
		t.Errorf("got %+v", set)
	}
}

func TestDecodeReadsEveryField(t *testing.T) {
	r := mustDecode(t, file(`{"id": "web", "name": "Web \"a\" 日本", "direction": "out", "action": "pass", "state": "disabled",
		"protocol": "tcp", "remote": ["192.0.2.0/24", "Host.Example.com", "2001:DB8::1"],
		"ports": ["443", "8000-8010"], "interface": "en0", "log": "on", "note": "žluť"}`)).Rules[0]
	got := fmt.Sprint(r.ID, r.Name, r.Direction, r.Action, r.State, r.Protocol, FormatRemote(r.Remote),
		FormatPorts(r.Ports), r.Interface, r.Log, r.Note)
	want := fmt.Sprint(ID{"web"}, Name{`Web "a" 日本`}, Out, Pass, Disabled, TCP, "192.0.2.0/24, host.example.com, 2001:db8::1",
		"443, 8000-8010", Interface{"en0"}, LogOn, Note{"žluť"})
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestDecodeAcceptsRemoteAnyAndNoRules(t *testing.T) {
	if set := mustDecode(t, file(rule("a", `, "remote": "any"`))); set.Rules[0].Remote != nil {
		t.Errorf("remote any gave %v", set.Rules[0].Remote)
	}
	if set := mustDecode(t, file()); len(set.Rules) != 0 {
		t.Errorf("got %v", set.Rules)
	}
}

// One case per rule of the format. Every message is compared in full.
func TestDecodeRejects(t *testing.T) {
	many := func(n int, entry string) string { return strings.TrimSuffix(strings.Repeat(entry+",", n), ",") }
	cases := []struct{ name, input, want string }{
		{"empty file", "", "line 1: not valid JSON"},
		{"syntax", "{\n\"version\": 1,\n!}", "line 3: not valid JSON"},
		{"truncated", `{"version": 1, "rules": [`, "line 1: not valid JSON"},
		{"trailing data", file() + "\n{}", "line 2: unexpected data after the end"},
		{"not UTF-8", "{\"\xff\": 1}", "not valid UTF-8 text"},
		{"too deep", strings.Repeat("[", 1000), "line 1: nested too deeply"},
		{"too large", file() + strings.Repeat(" ", MaxFileBytes), "the file must have at most 1048576 bytes"},
		{"not an object", "[]", "the file must hold an object"},
		{"no version", `{"rules": []}`, "version: is required"},
		{"no rules", `{"version": 1}`, "rules: is required"},
		{"other version", `{"version": 2, "rules": []}`, "version: must be the number 1, other versions are not supported"},
		{"version as string", `{"version": "1", "rules": []}`, "version: must be the number 1, other versions are not supported"},
		{"rules not a list", `{"version": 1, "rules": {}}`, "rules: must be a list"},
		{"unknown file field", `{"version": 1, "rules": [], "secret": 1}`, "unknown field on line 1"},
		{"repeated file field", `{"version": 1, "rules": [], "rules": []}`, "rules: is given twice, again on line 1"},
		{"too many rules", file(many(MaxRules+1, "{}")), "rules: must have at most 256 rules"},
		{"rule not an object", file("1"), "rule 1: must be an object"},
		{"unknown rule field", file(rule("a", ",\n\"secret\": 1")), "rule 1 (a): unknown field on line 2"},
		{"field in another case", file(rule("a", `, "Note": "x"`)), "rule 1 (a): unknown field on line 1"},
		{"repeated rule field", file(rule("a", `, "id": "b"`)), "rule 1 (a), id: is given twice, again on line 1"},
		{"no id", file(`{"direction": "in", "action": "pass"}`), "rule 1, id: is required"},
		{"no direction", file(`{"id": "a", "action": "pass"}`), "rule 1 (a), direction: is required"},
		{"no action", file(`{"id": "a", "direction": "in"}`), "rule 1 (a), action: is required"},
		{"duplicate id", file(rule("a", ""), rule("a", "")), "rule 2 (a), id: is already used by rule 1"},
		{"error of a rule with a name", file(rule("a", `, "name": "My \"rule\"", "ports": ["1"]`)), `rule 1 ("My \"rule\""), ports: are only possible with protocol tcp or udp`},
		{"name with a line break", file(rule("a", `, "name": "x\npass in"`)), "rule 1 (a), name: must consist of visible characters on one line"},
		{"null", file(rule("a", `, "note": null`)), "rule 1 (a), note: must be a string"},
		{"unknown value", file(rule("a", `, "state": "secret"`)), "rule 1 (a), state: must be one of: enabled, disabled"},
		{"remote as string", file(rule("a", `, "remote": "192.0.2.1"`)), `rule 1 (a), remote: must be "any" or a list of addresses, networks and host names`},
		{"empty remote", file(rule("a", `, "remote": []`)), "rule 1 (a), remote: must not be an empty list, leave the field out to match everything"},
		{"remote entry", file(rule("a", `, "remote": ["192.0.2.1", 1]`)), "rule 1 (a), remote, entry 2: must be a string"},
		{"too many remotes", file(rule("a", `, "remote": [`+many(MaxRemotes+1, `"192.0.2.1"`)+`]`)), "rule 1 (a), remote: must have at most 256 entries"},
		{"ports as number", file(rule("a", `, "protocol": "tcp", "ports": 443`)), "rule 1 (a), ports: must be a list of strings"},
		{"empty ports", file(rule("a", `, "protocol": "tcp", "ports": []`)), "rule 1 (a), ports: must not be an empty list, leave the field out to match everything"},
		{"too many ports", file(rule("a", `, "protocol": "tcp", "ports": [`+many(MaxPorts+1, `"1"`)+`]`)), "rule 1 (a), ports: must have at most 32 entries"},
		{"ports with any", file(rule("a", `, "ports": ["1"]`)), "rule 1 (a), ports: are only possible with protocol tcp or udp"},
		{"ports with icmp", file(rule("a", `, "protocol": "icmp", "ports": ["1"]`)), "rule 1 (a), ports: are only possible with protocol tcp or udp"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set, err := Decode([]byte(c.input))
			if err == nil || err.Error() != c.want {
				t.Errorf("got  %v\nwant %s", err, c.want)
			}
			if set.Rules != nil {
				t.Errorf("a set came with the error: %v", set)
			}
		})
	}
}

func TestDecodeCollectsAllErrors(t *testing.T) {
	_, err := Decode([]byte(file(
		rule("A", `, "ports": ["0", "443", "9-1"], "protocol": "secret"`),
		rule("b", `, "interface": "en 0", "remote": ["192.0.2.300"]`))))
	want := []FieldError{ // the ports are not reported as misplaced while the protocol is unknown
		{Rule: 1, Field: FieldID}, {Rule: 1, Field: FieldPorts, Item: 1}, {Rule: 1, Field: FieldPorts, Item: 3},
		{Rule: 1, Field: FieldProtocol},
		{Rule: 2, ID: ID{"b"}, Field: FieldInterface}, {Rule: 2, ID: ID{"b"}, Field: FieldRemote, Item: 1},
	}
	var errs Errors
	if !errors.As(err, &errs) || len(errs) != len(want) {
		t.Fatalf("got %v", err)
	}
	for i, e := range errs {
		e.Message = ""
		if e != want[i] {
			t.Errorf("error %d: got %+v, want %+v", i, e, want[i])
		}
	}
}

func TestDecodeBoundsTheReport(t *testing.T) {
	_, err := Decode([]byte(`{` + strings.Repeat(`"x": 1, `, 1000) + `"x": 1}`))
	var errs Errors
	if !errors.As(err, &errs) || len(errs) != maxErrors+1 || errs[maxErrors].Message != "more errors follow" {
		t.Errorf("got %d errors", len(errs))
	}
}

func TestEncodeIsStableAndLeavesDefaultsOut(t *testing.T) {
	set := mustDecode(t, file(
		rule("a", `, "note": "<&>", "name": "Číslo 1", "state": "enabled", "remote": "any", "interface": "any"`),
		rule("b", `, "protocol": "tcp", "ports": ["443-443"], "remote": ["192.0.2.1/32"], "log": "on"`)))
	want := `{
  "version": 1,
  "rules": [
    {
      "id": "a",
      "name": "Číslo 1",
      "direction": "in",
      "action": "block",
      "note": "<&>"
    },
    {
      "id": "b",
      "direction": "in",
      "action": "block",
      "protocol": "tcp",
      "remote": [
        "192.0.2.1"
      ],
      "ports": [
        "443"
      ],
      "log": "on"
    }
  ]
}
`
	data, err := Encode(set)
	if err != nil || string(data) != want {
		t.Fatalf("got %v\n%s", err, data)
	}
	if again := mustDecode(t, string(data)); !Diff(set, again).Empty() {
		t.Errorf("the round trip changed the set: %+v", again)
	}
}

func TestEncodeOfNoRulesDecodes(t *testing.T) {
	data, err := Encode(Set{})
	if err != nil {
		t.Fatal(err)
	}
	mustDecode(t, string(data))
}

func TestEncodeRejectsInvalidSet(t *testing.T) {
	if data, err := Encode(Set{Rules: []Rule{{}}}); err == nil || data != nil {
		t.Errorf("got %q, %v", data, err)
	}
}

func TestEncodeRejectsWhatDecodeWouldNotRead(t *testing.T) {
	long := Target{host: strings.Repeat(strings.Repeat("a", 60)+".", 4) + "example"}
	var set Set
	for i := range MaxRules {
		r := Rule{ID: ID{fmt.Sprintf("r%d", i)}, Direction: In, Action: Block}
		for range MaxRemotes {
			r.Remote = append(r.Remote, long)
		}
		set.Rules = append(set.Rules, r)
	}
	if _, err := Encode(set); err == nil {
		t.Error("accepted")
	}
}
