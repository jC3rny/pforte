// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestWarnings(t *testing.T) {
	for rule, want := range map[string]Risk{
		`"direction":"in","action":"pass"`:                                          RiskFinalPass,
		`"direction":"in","action":"pass","state":"disabled"`:                       0,
		`"direction":"in","action":"block"`:                                         RiskNeighbourDiscovery,
		`"direction":"out","action":"block","protocol":"icmp","interface":"en0"`:    RiskNeighbourDiscovery,
		`"direction":"out","action":"block","protocol":"icmp","state":"disabled"`:   0,
		`"direction":"out","action":"block","protocol":"icmp","remote":["::1"]`:     0,
		`"direction":"in","action":"block","protocol":"tcp"`:                        0,
		`"direction":"in","action":"block","protocol":"udp","ports":["1-65535"]`:    0,
		`"direction":"in","action":"block","remote":["192.0.2.0/24","example.com"]`: 0,
	} {
		set, err := Decode([]byte(`{"version":1,"rules":[{"id":"a",` + rule + `}]}`))
		if err != nil {
			t.Fatal(err)
		}
		got := Warnings(set)
		if want == 0 && len(got) == 0 {
			continue
		}
		if len(got) != 1 || got[0].Risk != want || got[0].Rule.String() != "a" {
			t.Errorf("%s: %v, want %v", rule, got, want)
		}
	}
}

// pair gives the warning of the second of two rules, which are fields of JSON without direction and action.
func pair(t *testing.T, first, second string) Risk {
	t.Helper()
	if !strings.Contains(first, "direction") {
		first = `"direction":"in",` + first
	}
	for _, w := range Warnings(mustDecode(t, fmt.Sprintf(`{"version":1,"rules":[{"id":"a",%s},{"id":"b","direction":"in",%s}]}`, first, second))) {
		if w.Order() && w.Rule.String() == "b" && w.By.String() == "a" {
			return w.Risk
		} else if w.Order() {
			t.Fatalf("%s, %s: %+v", first, second, w)
		}
	}
	return 0
}

func TestRuleThatComesTooLate(t *testing.T) {
	const pass, block, never, late = `"action":"pass"`, `"action":"block"`, RiskNeverApplies, RiskTooLate
	remote := func(list ...string) string { return `,"remote":["` + strings.Join(list, `","`) + `"]` }
	ports := func(protocol string, list ...string) string {
		return `,"protocol":"` + protocol + `","ports":["` + strings.Join(list, `","`) + `"]`
	}
	for name, c := range map[string]struct {
		first, second string
		want          Risk
	}{
		// What decides, with the same traffic.
		"block, block":             {block, block, never},
		"block, pass":              {block, pass, never},
		"pass, pass":               {pass, pass, never},
		"pass, block":              {pass, block, late}, // TCP without a known connection gets past the pass rule
		"pass, block tcp":          {pass, block + `,"protocol":"tcp"`, late},
		"pass tcp, block tcp":      {pass + `,"protocol":"tcp"`, block + `,"protocol":"tcp"`, late},
		"pass, block udp":          {pass, block + `,"protocol":"udp"`, never},
		"pass icmp, block icmp":    {pass + `,"protocol":"icmp"`, block + `,"protocol":"icmp"`, never},
		"pass tcp, pass tcp":       {pass + `,"protocol":"tcp"`, pass + `,"protocol":"tcp"`, never},
		"the first is disabled":    {block + `,"state":"disabled"`, block, 0},
		"the second is disabled":   {block, block + `,"state":"disabled"`, 0},
		"the log does not matter":  {block + `,"log":"on"`, block, never},
		"the name does not matter": {block + `,"name":"x"`, block + `,"note":"y"`, never},
		// Near misses: a part is not covered.
		"another direction":         {`"direction":"out",` + block, block, 0},
		"protocol":                  {block + `,"protocol":"tcp"`, block, 0},
		"another protocol":          {block + `,"protocol":"tcp"`, block + `,"protocol":"udp"`, 0},
		"interface":                 {block + `,"interface":"en0"`, block, 0},
		"another interface":         {block + `,"interface":"en0"`, block + `,"interface":"en1"`, 0},
		"same interface":            {block + `,"interface":"en0"`, block + `,"interface":"en0"`, never},
		"any interface":             {block, block + `,"interface":"en0"`, never},
		"port in a range":           {block + ports("tcp", "8000-8010"), block + ports("tcp", "8005", "8010"), never},
		"one port outside":          {block + ports("tcp", "8000-8010"), block + ports("tcp", "8005", "8011"), 0},
		"range over the end":        {block + ports("tcp", "8000-8010"), block + ports("tcp", "8010-8011"), 0},
		"range in ports that touch": {block + ports("tcp", "81-90", "80", "85-100"), block + ports("tcp", "80-100"), never},
		"range in a range":          {block + ports("tcp", "80-100", "85-90"), block + ports("tcp", "95"), never},
		"range over a gap":          {block + ports("tcp", "80-89", "91-100"), block + ports("tcp", "80-100"), 0},
		"all ports are more":        {block + ports("tcp", "1-65535"), block + `,"protocol":"tcp"`, 0},
		"ports of all":              {block + `,"protocol":"tcp"`, block + ports("tcp", "1-65535"), never},
		"any protocol has ports":    {block, block + ports("udp", "53"), never},
		"same network":              {block + remote("192.0.2.0/24"), block + remote("192.0.2.0/24"), never},
		"network in a network":      {block + remote("198.51.100.0/24", "192.0.2.0/24"), block + remote("192.0.2.64/26", "192.0.2.255", "198.51.100.0"), never},
		"network around it":         {block + remote("192.0.2.0/25"), block + remote("192.0.2.0/24"), 0},
		"network beside it":         {block + remote("192.0.2.0/24"), block + remote("192.0.3.0"), 0},
		"network before it":         {block + remote("192.0.2.0/24"), block + remote("192.0.1.255"), 0},
		"one of two":                {block + remote("192.0.2.0/24"), block + remote("192.0.2.1", "203.0.113.1"), 0},
		"nested networks":           {block + remote("192.0.2.0/24", "192.0.2.0/30", "192.0.2.64/26"), block + remote("192.0.2.200"), never},
		"halves of a network":       {block + remote("192.0.2.0/25", "192.0.2.128/25"), block + remote("192.0.2.0/24"), 0}, // not claimed
		"any of a network":          {block + remote("192.0.2.0/24"), block, 0},
		"network of any":            {block, block + remote("192.0.2.0/24", "h.example.com"), never},
		"ipv4 and ipv6":             {block + remote("0.0.0.0/1", "128.0.0.0/1"), block + remote("2001:db8::1"), 0},
		"ipv6 and ipv4":             {block + remote("::/1", "8000::/1"), block + remote("192.0.2.1"), 0},
		"ipv6 in ipv6":              {block + remote("192.0.2.0/24", "2001:db8::/32"), block + remote("2001:db8:1::/48"), never},
		"same host":                 {block + remote("h.example.com", "192.0.2.1"), block + remote("H.example.com"), never},
		"another host":              {block + remote("h.example.com"), block + remote("i.example.com"), 0},
		"host in a network":         {block + remote("0.0.0.0/1", "128.0.0.0/1", "::/1", "8000::/1"), block + remote("h.example.com"), 0},
		"network in a host":         {block + remote("h.example.com"), block + remote("192.0.2.1"), 0},
	} {
		if got := pair(t, c.first, c.second); got != c.want {
			t.Errorf("%s: risk %d, want %d", name, got, c.want)
		}
	}
}

func TestWhichEarlierRule(t *testing.T) {
	tell := func(list ...string) (out []string) {
		for _, w := range Warnings(mustDecode(t, file(list...))) {
			out = append(out, w.String())
		}
		return out
	}
	r := func(id, action, extra string) string {
		return fmt.Sprintf(`{"id": %q, "direction": "in", "action": %q%s}`, id, action, extra)
	}
	const tcp22, tcp = `, "protocol": "tcp", "ports": ["22"]`, `, "protocol": "tcp"`
	for name, c := range map[string]struct {
		rules []string
		want  []string // the end of the list
	}{
		"names": {[]string{r("x", "block", tcp), r("a", "block", tcp+`, "name": "SSH odkudkoli"`), r("b", "pass", tcp22+`, "name": "SSH z domácí sítě"`)},
			[]string{`rule "SSH odkudkoli" never applies, rule 1 (x) above it already covers the same traffic`,
				`rule "SSH z domácí sítě" never applies, rule 1 (x) above it already covers the same traffic`}},
		"no names": {[]string{r("a", "pass", tcp), r("b", "block", tcp22)},
			[]string{"rule b blocks no new connection, rule 1 (a) above it already passes the same traffic"}},
		// The block rule takes what the pass rule has left, so it is the one that counts.
		"pass, block, block": {[]string{r("a", "pass", tcp), r("b", "block", ""), r("c", "block", tcp22)},
			[]string{"rule c never applies, rule 2 (b) above it already covers the same traffic"}},
		// Together they cover it, but no single one does.
		"two halves": {[]string{r("a", "block", `, "protocol": "tcp", "ports": ["1-100"]`), r("b", "block", `, "protocol": "tcp", "ports": ["101-65535"]`),
			r("c", "block", `, "protocol": "tcp", "ports": ["50-150"]`)}, nil},
	} {
		got := tell(c.rules...)
		if len(got) < len(c.want) || strings.Join(got[len(got)-len(c.want):], "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s: %q", name, got)
		}
		if c.want == nil && got != nil {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// The helper runs this as root on a file of the user, so the largest file must not keep it busy.
func TestWarningsOfTheLargestSet(t *testing.T) {
	var set Set
	for i := range MaxRules {
		r := Rule{ID: ID{fmt.Sprintf("r%d", i)}, Direction: In, Action: Block}
		for n := range MaxRemotes { // only the last network is not covered
			network := fmt.Sprintf("10.%d.%d.0/24", n/4, n%4*4)
			if n == MaxRemotes-1 {
				network = fmt.Sprintf("192.168.%d.0/24", i)
			}
			target, err := ParseTarget(network)
			if err != nil {
				t.Fatal(err)
			}
			r.Remote = append(r.Remote, target)
		}
		set.Rules = append(set.Rules, r)
	}
	start := time.Now()
	if w := Warnings(set); len(w) != 0 {
		t.Errorf("%d warnings", len(w))
	}
	if took := time.Since(start); took > 20*time.Second { // about a second, with the race detector and a busy machine more
		t.Errorf("it took %s", took)
	} else {
		t.Logf("it took %s", took)
	}
}
