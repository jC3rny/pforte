// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Command pfortectl is the helper of pforte that validates, renders and loads the rules. It is the
// only part that runs as root and depends on the Go standard library only; make lint checks that.
// This file only picks the command, the work is done in internal/helper.
//
// Exit codes: 0 done; 1 failed, for apply: the draft was not loaded; 2 wrong usage; 3 apply was not
// confirmed and the previous rules are active again; 4 a rollback failed, in apply or of an
// earlier apply in apply, boot and refresh, or its record cannot be read, and the unconfirmed rules
// may still be active.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jC3rny/pforte/internal/helper/apply"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/rules"
)

const name = "pfortectl"

const (
	exitOK          = 0
	exitFailed      = 1
	exitUsage       = 2
	exitUnconfirmed = 3
	exitStuck       = 4
)

// streams are where a command reads answers and writes to.
type streams struct {
	in       io.Reader
	out, err io.Writer
}

func main() {
	h, err := host.Real()
	if err != nil {
		complain(os.Stderr, err.Error())
		os.Exit(exitFailed)
	}
	os.Exit(dispatch(context.Background(), h, os.Args[1:], streams{os.Stdin, os.Stdout, os.Stderr}))
}

func dispatch(ctx context.Context, h *host.Host, args []string, std streams) int {
	if len(args) == 0 {
		usage(std.err)
		return exitUsage
	}
	switch args[0] {
	case "help", "-h", "--help":
		usage(std.out)
		return exitOK
	}
	for _, c := range commands {
		if c.name != args[0] {
			continue
		}
		call, ok := c.parse(args[1:])
		if !ok {
			complain(std.err, "usage: "+c.line())
			return exitUsage
		}
		if err := c.authorize(h); err != nil {
			complain(std.err, err.Error())
			return exitFailed
		}
		if err := c.run(ctx, h, call, std); err != nil {
			complain(std.err, err.Error())
			return exitCode(err)
		}
		return exitOK
	}
	complain(std.err, fmt.Sprintf("unknown command %q, see %s help", args[0], name))
	return exitUsage
}

func exitCode(err error) int {
	var unconfirmed *apply.Unconfirmed
	var stuck *rollback.Stuck
	switch {
	case errors.As(err, &stuck):
		return exitStuck
	case errors.As(err, &unconfirmed):
		return exitUnconfirmed
	default:
		return exitFailed
	}
}

func usage(out io.Writer) {
	var text strings.Builder
	text.WriteString("Usage:\n")
	for _, c := range append(commands[:len(commands):len(commands)], command{name: "help", summary: "show this help"}) {
		if !c.hidden {
			fmt.Fprintf(&text, "  %s\n      %s\n", c.line(), c.summary)
		}
	}
	// The UI reads this line to find out whether this program understands its drafts.
	text.WriteString(report.FieldsPrefix)
	for _, field := range rules.RuleFields() {
		text.WriteString(" " + string(field))
	}
	text.WriteString("\n")
	_, _ = io.WriteString(out, text.String()) // nowhere left to report a failure to
}

func complain(out io.Writer, message string) {
	_, _ = io.WriteString(out, name+": "+message+"\n") // nowhere left to report a failure to
}
