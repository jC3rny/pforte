// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package check

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jC3rny/pforte/internal/rules"
)

// table is a resolver that knows only its own entries. An empty entry is an answer without addresses.
type table map[string][]netip.Addr

func (t table) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	addrs, ok := t[host]
	if !ok || network != "ip" {
		return nil, errors.New("no such host\x1b[31m")
	}
	return addrs, nil
}

var resolver = table{"ok.example.com": {netip.MustParseAddr("192.0.2.7")}, "empty.example.com": {}}

func draft(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunPrintsTheRules(t *testing.T) {
	path := draft(t, `{"version":1,"rules":[{"id":"a","direction":"out","action":"block","remote":["ok.example.com"]}]}`)
	var out, notes bytes.Buffer
	if err := Run(t.Context(), resolver, path, &out, &notes); err != nil {
		t.Fatal(err)
	}
	if notes.Len() > 0 {
		t.Errorf("warnings: %s", notes.String())
	}
	for _, want := range []string{"table <r_a> { 192.0.2.7 }", `block out quick from any to <r_a> label "a"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRunFollowsALinkedDraft(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(draft(t, `{"version":1,"rules":[]}`), link); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), resolver, link, io.Discard, io.Discard); err != nil {
		t.Error(err)
	}
}

func TestRunRejects(t *testing.T) {
	host := func(name string) string {
		return `{"version":1,"rules":[{"id":"a","direction":"out","action":"block","remote":["` + name + `"]}]}`
	}
	for name, c := range map[string]struct{ path, want string }{
		"invalid draft": {draft(t, `{"version":1}`), "rules: is required"},
		"unknown host":  {draft(t, host("gone.example.com")), `host gone.example.com does not resolve: "no such host\x1b[31m"`},
		"empty answer":  {draft(t, host("empty.example.com")), "host empty.example.com does not resolve"},
		"missing file":  {filepath.Join(t.TempDir(), "a\x1b"), `a\x1b": no such file`},
		"directory":     {t.TempDir(), "is not a regular file"},
		"too large":     {draft(t, strings.Repeat(" ", rules.MaxFileBytes+10)), "at most 1048576 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			err := Run(t.Context(), resolver, c.path, &out, io.Discard)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			if out.Len() > 0 {
				t.Errorf("printed %q", out.String())
			}
		})
	}
}

func TestRunPrintsWarningsApart(t *testing.T) {
	path := draft(t, `{"version":1,"rules":[{"id":"a","direction":"in","action":"pass"}]}`)
	var out, notes bytes.Buffer
	if err := Run(t.Context(), resolver, path, &out, &notes); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notes.String(), "Warning: rule a: ") || strings.Contains(out.String(), "Warning") {
		t.Errorf("rules:\n%s\nnotes:\n%s", out.String(), notes.String())
	}
}
