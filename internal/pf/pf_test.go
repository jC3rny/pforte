// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package pf_test

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/pf/pftest"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "test-as-pfctl" {
		os.Exit(pftest.Main(os.Args[2], os.Args[3:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func script(t *testing.T, text string) string {
	t.Helper()
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	syscall.ForkLock.RLock() // no child may hold the file open for writing when it is started
	defer syscall.ForkLock.RUnlock()
	if err := dir.WriteFile("pfctl", []byte("#!/bin/sh\n"+text+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir.Name(), "pfctl")
}

func newPF(t *testing.T) (*pf.Client, pftest.Machine) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m, err := pftest.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return pf.New(script(t, "exec '"+program+"' test-as-pfctl '"+m.Dir+"' \"$@\""), 10*time.Second), m
}

const text = "# comment\ntable <r_a> { 192.0.2.1 2001:db8::/32 }\nblock in quick from <r_a> to any label \"a\"\n"

// What pf shows must load again and then show the same.
func TestLiveRoundTrip(t *testing.T) {
	c, _ := newPF(t)
	ctx := t.Context()
	if live, err := c.Live(ctx); err != nil || !live.Empty() {
		t.Fatalf("missing anchor: %+v, %v", live, err)
	}
	if err := c.Load(ctx, []byte(text)); err != nil {
		t.Fatal(err)
	}
	first, err := c.Live(ctx)
	if err != nil || first.Empty() || !first.Tables[0].Same([]string{"2001:db8::/32", "192.0.2.1", "192.0.2.1"}) {
		t.Fatalf("%+v, %v", first, err)
	}
	if err := c.Load(ctx, first.Text()); err != nil {
		t.Fatal(err)
	}
	second, err := c.Live(ctx)
	if err != nil || string(second.Text()) != string(first.Text()) {
		t.Errorf("%s\n%v", second.Text(), err)
	}
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Flush(ctx); err != nil {
		t.Errorf("flush of an empty anchor: %v", err)
	}
}

func TestFlushRemovesTablesWithoutRules(t *testing.T) {
	c, m := newPF(t)
	s, err := m.Load()
	if err != nil {
		t.Fatal(err)
	}
	s.Rules, s.Tables = "block drop all\n", map[string][]string{"left": {"192.0.2.1"}}
	if err := m.Save(s); err != nil {
		t.Fatal(err)
	}
	if err := c.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if live, err := c.Live(t.Context()); err != nil || !live.Empty() {
		t.Errorf("%+v, %v", live, err)
	}
}

func TestReplaceTableChecksTheName(t *testing.T) {
	c, m := newPF(t)
	for _, name := range []string{"", "-f", "a b", "a>", strings.Repeat("a", 32)} {
		if err := c.ReplaceTable(t.Context(), name, nil); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if calls, err := m.Calls(); err != nil || len(calls) != 0 {
		t.Errorf("pfctl was called: %v, %v", calls, err)
	}
}

func TestKills(t *testing.T) {
	c, m := newPF(t)
	for _, k := range []struct {
		make   func(netip.Prefix) (pf.Kill, error)
		remote string
		want   []string
	}{
		{pf.KillFrom, "192.0.2.0/24", []string{"-k", "192.0.2.0/24"}},
		{pf.KillFrom, "2001:db8::1/128", []string{"-k", "2001:db8::1/128"}},
		{pf.KillTo, "192.0.2.1/32", []string{"-k", "0.0.0.0/0", "-k", "192.0.2.1/32"}},
		{pf.KillTo, "2001:db8::/32", []string{"-k", "::/0", "-k", "2001:db8::/32"}},
	} {
		kill, err := k.make(netip.MustParsePrefix(k.remote))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.KillStates(t.Context(), kill); err != nil {
			t.Fatal(err)
		}
		calls, err := m.Calls()
		if err != nil {
			t.Fatal(err)
		}
		if got := calls[len(calls)-1].Args; !slices.Equal(got, k.want) {
			t.Errorf("got %q, want %q", got, k.want)
		}
	}
	for _, remote := range []netip.Prefix{{}, netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0"), netip.MustParsePrefix("::ffff:0:0/96")} {
		for _, make := range []func(netip.Prefix) (pf.Kill, error){pf.KillFrom, pf.KillTo} {
			if _, err := make(remote); err == nil {
				t.Errorf("accepted %s", remote)
			}
		}
	}
	if err := c.KillStates(t.Context(), pf.Kill{}); err == nil {
		t.Error("accepted an empty selection")
	}
}

// The real pfctl exits with 0 after some failed ioctls and prints notes after success.
func TestExitCodeAndOutputDecide(t *testing.T) {
	for name, c := range map[string]struct {
		script string
		ok     bool
	}{
		"enabled, with notes":  {`echo "No ALTQ support in kernel" >&2; echo "Status: Enabled for 1 days"`, true},
		"failed ioctl, exit 0": {`echo "Status: Enabled"; echo "pfctl: DIOCGETSTATUS: Permission denied" >&2`, false},
		"exit 1":               {`echo "Status: Enabled"; exit 1`, false},
		"no status":            {`echo hello`, false},
		"unknown status":       {`echo "Status: Perhaps"`, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := pf.New(script(t, c.script), 10*time.Second).Enabled(t.Context())
			if (err == nil) != c.ok || got != c.ok {
				t.Errorf("%v, %v", got, err)
			}
		})
	}
}

func TestUnusableOutput(t *testing.T) {
	anchors := `case "$*" in *Anchors*) echo "  com.apple/900.pforte";; `
	for name, c := range map[string]struct {
		script string
		call   func(*pf.Client) error
	}{
		"no token":      {`echo "pf enabled"`, func(c *pf.Client) error { _, err := c.Enable(t.Context()); return err }},
		"odd token":     {`echo "Token : x"`, func(c *pf.Client) error { _, err := c.Enable(t.Context()); return err }},
		"odd counters":  {`echo "a 1 2"`, func(c *pf.Client) error { _, err := c.Counters(t.Context()); return err }},
		"odd number":    {`echo "a 1 2 3 4 5 6 x"`, func(c *pf.Client) error { _, err := c.Counters(t.Context()); return err }},
		"odd table":     {anchors + `*Tables*) echo "a>b";; esac`, func(c *pf.Client) error { _, err := c.Live(t.Context()); return err }},
		"odd address":   {anchors + `*Tables*) echo a;; *show*) echo "all;";; esac`, func(c *pf.Client) error { _, err := c.Live(t.Context()); return err }},
		"missing pfctl": {"", func(*pf.Client) error { return pf.New("/nonexistent/pfctl", time.Second).Check(t.Context(), nil) }},
	} {
		t.Run(name, func(t *testing.T) {
			if err := c.call(pf.New(script(t, c.script), 10*time.Second)); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestCountersAreSummedByLabel(t *testing.T) {
	c := pf.New(script(t, `echo "a 1 2 3 4 5 6 7"; echo "b 0 0 0 0 0 0 0"; echo "a 10 20 30 40 50 60 70"`), 10*time.Second)
	got, err := c.Counters(t.Context())
	if err != nil || len(got) != 2 || got["a"] != (pf.Counters{Evaluations: 11, Packets: 22, Bytes: 33, PacketsIn: 44, BytesIn: 55, PacketsOut: 66, BytesOut: 77}) {
		t.Errorf("%+v, %v", got, err)
	}
}
