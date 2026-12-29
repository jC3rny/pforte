// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package command

import (
	"os"
	"strings"
	"testing"
	"time"
)

func shell(timeout time.Duration) Tool { return Tool{Path: "/bin/sh", Timeout: timeout} }

func TestRun(t *testing.T) {
	t.Setenv("PFORTE_TEST", "leaked")
	out, err := shell(10*time.Second).Run(t.Context(), []byte("in"), "-c", `cat; pwd; echo "$PFORTE_TEST$LC_ALL" >&2`)
	if err != nil || out.Stdout != "in/\n" || out.Stderr != "C\n" {
		t.Errorf("%+v, %v", out, err)
	}
	_, err = shell(10*time.Second).Run(t.Context(), nil, "-c", `echo "$(printf 'bad\033[31m')" >&2; exit 3`)
	if err == nil || !strings.Contains(err.Error(), "exit status 3: bad?[31m") {
		t.Errorf("%v", err)
	}
}

func TestTimeout(t *testing.T) {
	start := time.Now()
	// The background sleep keeps the output pipe open after the shell was killed.
	_, err := shell(200*time.Millisecond).Run(t.Context(), nil, "-c", "sleep 30 & sleep 30")
	if err == nil || !strings.Contains(err.Error(), "no answer within 200ms") || time.Since(start) > 15*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
}

func TestTooMuchOutput(t *testing.T) {
	out, err := shell(30*time.Second).Run(t.Context(), nil, "-c", "head -c 9000000 /dev/zero")
	if err == nil || !strings.Contains(err.Error(), "too long") || len(out.Stdout) != maxOutputBytes {
		t.Errorf("%d bytes, %v", len(out.Stdout), err)
	}
}

func TestInheritedFileStaysOpen(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	tool := shell(10 * time.Second)
	tool.Inherit = []*os.File{writer}
	if _, err := tool.Run(t.Context(), nil, "-c", "echo held >&3"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	got := make([]byte, 5)
	if _, err := reader.Read(got); err != nil || string(got) != "held\n" {
		t.Errorf("%q, %v", got, err)
	}
}

func TestPrintable(t *testing.T) {
	text := "pfctl: Use of -f option, could result in flushing of rules\npresent in the main ruleset added by the system at startup.\n" +
		"See /etc/pf.conf for further details.\n\nstdin:1: syntax error\n\x1b[2Jpfctl: rules not loaded\n"
	if got := Printable(text); got != "stdin:1: syntax error; ?[2Jpfctl: rules not loaded" {
		t.Errorf("%q", got)
	}
	if got := Printable(strings.Repeat("ü", 1000)); len(got) > maxErrorBytes+3 || !strings.HasSuffix(got, "ü...") {
		t.Errorf("%d bytes: %q", len(got), got[len(got)-10:])
	}
}
