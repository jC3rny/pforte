// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package store

import (
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jC3rny/pforte/internal/helper/files"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/rules"
)

func confirmed(t *testing.T, host string) Rules {
	t.Helper()
	set, err := rules.Decode([]byte(`{"version":1,"rules":[{"id":"a","direction":"out","action":"block","remote":["` + host + `"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(set, Hosts{
		host:                {[]netip.Addr{netip.MustParseAddr("192.0.2.1")}, time.Unix(1000, 0).UTC()},
		"other.example.com": {[]netip.Addr{netip.MustParseAddr("192.0.2.9")}, time.Unix(1000, 0).UTC()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSameTables(t *testing.T) {
	const rule = `block drop out quick from any to <r_a> label "a"` + "\n"
	table := func(name, entry string) pf.Table { return pf.Table{Name: name, Entries: []string{entry}} }
	for name, c := range map[string]struct {
		rules  string
		tables []pf.Table
		want   bool
	}{
		"the same":                {rule, []pf.Table{table("r_a", "192.0.2.1")}, true},
		"other content":           {rule, []pf.Table{table("r_a", "192.0.2.2")}, false},
		"missing":                 {rule, nil, false},
		"one that no rule uses":   {rule, []pf.Table{table("r_a", "192.0.2.1"), table("r_b", "192.0.2.2")}, true},
		"one that some rule uses": {rule + "pass out quick from any to <r_b>\n", []pf.Table{table("r_a", "192.0.2.1"), table("r_b", "192.0.2.2")}, false},
	} {
		if got := confirmed(t, "one.example.com").SameTables(pf.Live{Rules: c.rules, Tables: c.tables}); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestCommitAndRead(t *testing.T) {
	dir := files.NewDir(t.TempDir(), 0)
	if _, err := Read(dir); !errors.Is(err, ErrNone) {
		t.Errorf("empty: %v", err)
	}
	first := confirmed(t, "one.example.com")
	if err := Commit(dir, nil, first); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil || string(got.JSON) != string(first.JSON) || len(got.Hosts) != 1 || !got.Hosts["one.example.com"].ResolvedAt.Equal(time.Unix(1000, 0)) {
		t.Errorf("%+v, %v", got, err)
	}
}

// Every interruption of a commit leaves rules that render: rules.json is replaced last, and the
// addresses of the old rules are still there.
func TestInterruptedCommitLeavesTheOldRulesUsable(t *testing.T) {
	path := t.TempDir()
	dir := files.NewDir(path, 0)
	first, second := confirmed(t, "one.example.com"), confirmed(t, "two.example.com")
	if err := Commit(dir, nil, first); err != nil {
		t.Fatal(err)
	}
	if err := Commit(dir, first.Hosts, second); err != nil {
		t.Fatal(err)
	}
	// As if it had stopped before the last rename.
	if err := os.WriteFile(dir.Path(rulesFile), first.JSON, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Repair(dir, got); err != nil {
		t.Fatal(err)
	}
	rendered, err := dir.Read(renderedFile, 1<<20)
	if err != nil || !strings.Contains(string(rendered), "192.0.2.1") {
		t.Errorf("%s, %v", rendered, err)
	}
	if len(got.Hosts) != 1 {
		t.Errorf("hosts of other rules: %v", got.Hosts)
	}
}

func TestFailedCommitRestoresTheOldFiles(t *testing.T) {
	first, second := confirmed(t, "one.example.com"), confirmed(t, "one.example.com")
	second.Hosts["one.example.com"] = Host{[]netip.Addr{netip.MustParseAddr("192.0.2.2")}, time.Unix(2000, 0).UTC()}
	block := func(t *testing.T, dir files.Dir) {
		t.Helper()
		if err := errors.Join(dir.Remove(rulesFile), os.Mkdir(dir.Path(rulesFile), 0o700)); err != nil {
			t.Fatal(err) // a file cannot replace a directory
		}
	}
	t.Run("replaced", func(t *testing.T) {
		dir := files.NewDir(t.TempDir(), 0)
		if err := Commit(dir, nil, first); err != nil {
			t.Fatal(err)
		}
		before := map[string]string{}
		for _, name := range []string{addressesFile, renderedFile} {
			data, err := dir.Read(name, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			before[name] = string(data)
		}
		block(t, dir)
		if err := Commit(dir, first.Hosts, second); err == nil {
			t.Fatal("no error")
		}
		for name, want := range before {
			if got, err := dir.Read(name, 1<<20); err != nil || string(got) != want {
				t.Errorf("%s: %v\n%s", name, err, got)
			}
		}
	})
	t.Run("new", func(t *testing.T) {
		path := t.TempDir()
		dir := files.NewDir(path, 0)
		block(t, dir)
		if err := Commit(dir, nil, second); err == nil {
			t.Fatal("no error")
		}
		if entries, err := os.ReadDir(path); err != nil || len(entries) != 1 {
			t.Errorf("left: %v, %v", entries, err)
		}
	})
}
