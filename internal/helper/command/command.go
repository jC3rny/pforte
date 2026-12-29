// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package command runs the few system tools the helper needs: an absolute path, no shell, a fixed
// environment, a time limit and a limit on the output.
package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

const (
	maxOutputBytes = 8 << 20
	maxErrorBytes  = 600
)

// Tool is one program. The zero value is not usable, every field but Inherit is required.
type Tool struct {
	Path    string        // absolute
	Timeout time.Duration // of one call; the program is killed when it is over
	// Inherit are descriptors that every started program holds open until it ends. This is how
	// others can tell that a program outlived the process that started it.
	Inherit []*os.File
}

// Output is what a program printed.
type Output struct {
	Stdout string
	Stderr string
}

// Run starts the program with args and stdin. The output is also returned with an error.
func (t Tool) Run(ctx context.Context, stdin []byte, args ...string) (Output, error) {
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	var stdout, stderr limited
	cmd := &exec.Cmd{
		Path: t.Path, Args: append([]string{t.Path}, args...), Dir: "/",
		Env:   []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"},
		Stdin: bytes.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		ExtraFiles: t.Inherit,
		WaitDelay:  time.Second, // for output pipes that a killed program left to a child
	}
	err := cmd.Start()
	if err == nil {
		stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
		err = cmd.Wait()
		stop()
	}
	out := Output{stdout.String(), stderr.String()}
	switch {
	case err != nil && ctx.Err() != nil:
		err = fmt.Errorf("no answer within %s", t.Timeout)
	case err == nil && (stdout.over || stderr.over):
		err = errors.New("the output is too long")
	case err == nil:
		return out, nil
	}
	return out, fmt.Errorf("%s %s: %w%s", t.Path, Printable(strings.Join(args, " ")), err, reason(out.Stderr))
}

func reason(stderr string) string {
	if text := Printable(stderr); text != "" {
		return ": " + text
	}
	return ""
}

// notes are lines that pfctl prints on stderr although nothing is wrong.
var notes = []string{
	"pfctl: Use of -f option, could result in flushing of rules",
	"present in the main ruleset added by the system at startup.",
	"See /etc/pf.conf for further details.",
	"No ALTQ support in kernel",
	"ALTQ related functions disabled",
}

// Printable makes the text of a foreign program fit for one line of a message: known notes left out,
// lines joined, control characters replaced, shortened.
func Printable(text string) string {
	var lines []string
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		known := line == ""
		for _, note := range notes {
			known = known || line == note
		}
		if !known {
			lines = append(lines, line)
		}
	}
	joined := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, strings.Join(lines, "; "))
	if len(joined) > maxErrorBytes {
		joined = strings.ToValidUTF8(joined[:maxErrorBytes], "") + "..."
	}
	return joined
}

// limited keeps the first maxOutputBytes. It takes the rest too, so that the program does not block.
// The buffer is not embedded: its ReadFrom would go around the limit.
type limited struct {
	kept bytes.Buffer
	over bool
}

func (l *limited) String() string { return l.kept.String() }

func (l *limited) Write(p []byte) (int, error) {
	if room := maxOutputBytes - l.kept.Len(); len(p) > room {
		l.over = true
		l.kept.Write(p[:room])
		return len(p), nil
	}
	return l.kept.Write(p)
}
