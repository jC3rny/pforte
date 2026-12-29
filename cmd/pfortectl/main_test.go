// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jC3rny/pforte/internal/helper/host"
)

// The numbers are an interface: README.md names them, and the UI has them in internal/ui/privileged.
// So they are written out here instead of the constants.
func TestExitCodes(t *testing.T) {
	m := newMachine(t)
	m.run(0, []string{"version"})
	m.run(1, []string{"apply", m.path("none.json")})
	m.run(2, []string{"apply"})
	m.start("apply", m.draft(blockHost)).asked().answer("no\n").ends(3)
	m.start("apply", m.draft(blockNet)).asked().answer("yes\n").ends(0)
	p := m.start("apply", m.draft(blockHost)).asked()
	m.plan("load", "fail", "fail", "fail")
	p.answer("no\n").ends(4)
}

func TestDispatch(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.json")
	for _, c := range []struct {
		name   string
		args   []string
		code   int
		out    string
		errOut string
	}{
		{"no command", nil, exitUsage, "", "pfortectl check <draft>"},
		{"flag without its value", []string{"apply", "x", "--sha256"}, exitUsage, "", "usage: pfortectl apply <draft> [--sha256 <hex>] [--json]"},
		{"empty hash", []string{"apply", "x", "--sha256="}, exitUsage, "", "usage: pfortectl apply"},
		{"unknown flag", []string{"apply", "x", "--force"}, exitUsage, "", "usage: pfortectl apply"},
		{"repeated flag", []string{"status", "--json", "--json"}, exitUsage, "", "usage: pfortectl status [--json]"},
		{"value for a flag without one", []string{"status", "--json=no"}, exitUsage, "", "usage: pfortectl status"},
		{"without root", []string{"off"}, exitFailed, "", "needs root, run it with sudo"},
		{"install without root", []string{"install", "--yes"}, exitFailed, "", "needs root, run it with sudo"},
		{"internal command without root", []string{"apply-watchdog"}, exitFailed, "", "needs root"},
		{"help", []string{"help"}, exitOK, "pfortectl check <draft>", ""},
		{"help for the UI", []string{"help"}, exitOK, "Fields of a rule: id name direction action state protocol remote ports interface log note\n", ""},
		{"version", []string{"version"}, exitOK, "AGPL-3.0-only", ""},
		{"unknown command", []string{"x\x1b"}, exitUsage, "", `unknown command "x\x1b"`},
		{"missing argument", []string{"check"}, exitUsage, "", "usage: pfortectl check <draft>"},
		{"extra argument", []string{"version", "x"}, exitUsage, "", "usage: pfortectl version"},
		{"failing command", []string{"check", missing}, exitFailed, "", "cannot read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			h := &host.Host{User: 501} // everything else is missing, so it must not be used
			if code := dispatch(t.Context(), h, c.args, streams{strings.NewReader(""), &out, &errOut}); code != c.code {
				t.Errorf("exit code %d, want %d", code, c.code)
			}
			if !strings.Contains(out.String(), c.out) || (c.out == "") != (out.Len() == 0) {
				t.Errorf("stdout %q, want %q", out.String(), c.out)
			}
			if !strings.Contains(errOut.String(), c.errOut) || (c.errOut == "") != (errOut.Len() == 0) {
				t.Errorf("stderr %q, want %q", errOut.String(), c.errOut)
			}
		})
	}
}
