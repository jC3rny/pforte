// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package privileged

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/jC3rny/pforte/internal/helper/report"
)

func TestApplyWaitsForTheUser(t *testing.T) {
	for name, c := range map[string]struct {
		script, typed, left string
		outcome             Outcome
	}{
		"Enter":                   {"exit 3", "x\nq", "q", RolledBack},
		"terminal is gone":        {"exit 0", "", "", Confirmed},
		"pfortectl reads first":   {`read answer; [ "$answer" = yes ]`, "yes\n\nq", "q", Confirmed},
		"stuck goes on in the UI": {"exit 4", "q", "q", Stuck},
		"killed by a signal":      {"kill -9 $$", "\nq", "q", Interrupted},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			helper := filepath.Join(dir, "pfortectl")
			if err := os.WriteFile(helper, []byte(c.script), 0o600); err != nil {
				t.Fatal(err)
			}
			// A file is passed on as it is, like a terminal, and both processes read on from the same place.
			in, err := os.CreateTemp(dir, "typed")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = in.Close() }()
			if _, err := in.WriteString(c.typed); err != nil {
				t.Fatal(err)
			}
			if _, err := in.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			// The shell stands in for sudo and reads the helper as a script.
			apply := Runner{Sudo: "/bin/sh", Helper: helper}.Apply("/draft", "00")
			var out bytes.Buffer
			apply.SetStdin(in)
			apply.SetStdout(&out)
			apply.SetStderr(&out)
			if err := apply.Run(); err != nil {
				t.Fatal(err)
			}
			if apply.End.Outcome != c.outcome || !strings.Contains(out.String(), c.outcome.String()) {
				t.Errorf("outcome %d, printed %q", apply.End.Outcome, out.String())
			}
			if left, err := io.ReadAll(in); err != nil || string(left) != c.left {
				t.Errorf("left %q for the UI, want %q (%v)", left, c.left, err)
			}
		})
	}
}

// quietly gives a Runner whose sudo runs script with the arguments of pfortectl.
func quietly(t *testing.T, script string) Runner {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sudo")
	// No fork while the file is open for writing, see the harness of internal/ui.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o700); err != nil { //nolint:gosec // it has to be executable
		t.Fatal(err)
	}
	return Runner{Sudo: path, Helper: "/helper"}
}

func start(t *testing.T, script string) *Session {
	t.Helper()
	s, err := quietly(t, script).Start("/draft", "00")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSessionAnswers(t *testing.T) {
	const ask = `echo '{"event":"message","text":"'"$*"'"}'; read -r answer; code=$?; echo "$code:$answer" >&2; exit 3`
	for name, c := range map[string]struct {
		answer func(*Session)
		got    string
	}{
		"confirmed": {(*Session).Confirm, "0:yes"},
		"rejected":  {(*Session).Reject, "1:"},
	} {
		s := start(t, ask)
		e, ok := s.Next()
		if want := (report.Event{Kind: report.EventMessage, Text: "-n /helper apply /draft --sha256 00 --json"}); !ok || e != want {
			t.Errorf("%s: got %+v", name, e)
		}
		c.answer(s)
		if _, ok := s.Next(); ok {
			t.Errorf("%s: an event after the end", name)
		}
		if got := s.End(); got != (End{RolledBack, c.got}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// In the background of the terminal, sudo cannot take keys. In the same session it finds the password.
func TestSessionIsInTheBackground(t *testing.T) {
	s := start(t, "ps -o pgid= -o sid= -p $$ >&2")
	s.Next()
	ids := strings.Fields(s.End().Printed)
	own, err := exec.Command("ps", "-o", "pgid=", "-o", "sid=", "-p", strconv.Itoa(os.Getpid())).Output() //nolint:gosec // a number
	if err != nil {
		t.Fatal(err)
	}
	test := strings.Fields(string(own))
	if len(ids) != 2 || len(test) != 2 || ids[0] == test[0] || ids[1] != test[1] {
		t.Errorf("process group and session %v, those of the test are %v", ids, test)
	}
}

func TestSessionWithUnusableOutput(t *testing.T) {
	for name, script := range map[string]string{
		"text":          "echo hello; echo more",
		"endless line":  "head -c 3000000 /dev/zero; echo",
		"endless lines": "yes | head -c 3000000",
	} {
		s := start(t, script+"; read -r answer || exit 3")
		if e, ok := s.Next(); ok {
			t.Errorf("%s: event %+v", name, e)
		}
		if end := s.End(); end.Outcome != RolledBack || end.Printed == "" {
			t.Errorf("%s: %+v", name, end)
		}
	}
}

func TestExitCodesOfPfortectl(t *testing.T) {
	// Written out, because they are an interface. cmd/pfortectl/main_test.go has the other side.
	for code, want := range map[int]Outcome{0: Confirmed, 1: Refused, 2: Mismatch, 3: RolledBack, 4: Stuck, 9: Interrupted} {
		s := start(t, "exit "+strconv.Itoa(code))
		s.Next()
		if got := s.End().Outcome; got != want {
			t.Errorf("exit code %d gives %d, want %d", code, got, want)
		}
	}
}

func TestQuietCommandsNeverAsk(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	r := quietly(t, "echo \"$*\" >>'"+log+"'; exit 1")
	if r.Remembers() == nil {
		t.Error("a sudo that fails does not remember")
	}
	if _, err := r.QuietStatus(); err == nil {
		t.Error("a status from nowhere")
	}
	calls, err := os.ReadFile(log) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}
	if want := "-n /helper version\n-n /helper status --json\n"; string(calls) != want {
		t.Errorf("sudo got %q, want %q", calls, want)
	}
}
