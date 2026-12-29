// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Command pforte is the terminal UI: it edits the draft of the rules and calls pfortectl through sudo
// to apply it. It runs as the user. This file reads arguments and environment, the work is done in
// internal/ui.
//
// Exit codes: 0 done; 1 failed; 2 wrong usage; 130 interrupted by a signal.
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/jC3rny/pforte/internal/notice"
	"github.com/jC3rny/pforte/internal/ui"
	"github.com/jC3rny/pforte/internal/ui/draft"
	"github.com/jC3rny/pforte/internal/ui/privileged"
)

const usage = `Usage:
  pforte [--draft <path>]
      open the terminal UI for the rules of the macOS packet filter
      (default draft: $XDG_CONFIG_HOME/pforte/rules.json or ~/.config/pforte/rules.json,
      colours: config.json in the same directory)
  pforte completion zsh
      print the completion script for zsh, for pforte and pfortectl. Load it in ~/.zshrc after compinit:
      eval "$(pforte completion zsh)"
  pforte version
      show version, license and source
  pforte help
      show this help
`

//go:embed completion.zsh
var zshCompletion string

const (
	exitOK          = 0
	exitFailed      = 1
	exitUsage       = 2
	exitInterrupted = 130
)

// system is what main reads from outside.
type system struct {
	os       string
	uid      int
	terminal bool // both input and output are one
	getenv   func(string) string
	run      func(ui.Options) (farewell string, err error)
}

func main() {
	os.Exit(start(os.Args[1:], system{
		os:       runtime.GOOS,
		uid:      os.Getuid(),
		terminal: term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()),
		getenv:   os.Getenv,
		run: func(options ui.Options) (string, error) {
			model := ui.New(options)
			_, err := tea.NewProgram(model).Run()
			return model.Farewell(), err
		},
	}, os.Stdout, os.Stderr))
}

func start(args []string, sys system, out, errOut io.Writer) int {
	fail := func(code int, message string) int {
		_, _ = fmt.Fprintln(errOut, "pforte: "+message) // nowhere left to report a failure to
		return code
	}
	path := ""
	switch {
	case len(args) == 0:
	case len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help"):
		_, _ = io.WriteString(out, usage)
		return exitOK
	case len(args) == 1 && (args[0] == "version" || args[0] == "--version"):
		_, _ = io.WriteString(out, notice.Text("pforte"))
		return exitOK
	case len(args) == 2 && args[0] == "completion" && args[1] == "zsh":
		_, _ = io.WriteString(out, zshCompletion)
		return exitOK
	case args[0] == "completion":
		return fail(exitUsage, "completion needs the name of a shell, and zsh is the only one it knows\n"+usage)
	case len(args) == 2 && args[0] == "--draft":
		path = args[1]
	case len(args) == 1 && strings.HasPrefix(args[0], "--draft="):
		path = strings.TrimPrefix(args[0], "--draft=")
	default:
		return fail(exitUsage, "unknown arguments\n"+usage)
	}
	if len(args) > 0 && path == "" {
		return fail(exitUsage, "--draft needs a path\n"+usage)
	}
	switch {
	case sys.os != "darwin":
		return fail(exitFailed, "this program manages the packet filter of macOS and works only there")
	case sys.uid == 0:
		// The draft would belong to root, and the UI has no reason to be root.
		return fail(exitFailed, "run it without sudo, it asks for root only when you apply the rules")
	case !sys.terminal:
		return fail(exitFailed, "needs a terminal for input and output")
	}
	var err error
	if path == "" {
		path, err = draft.Locate(sys.getenv("XDG_CONFIG_HOME"), sys.getenv("HOME"), draft.Name)
	} else {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		return fail(exitFailed, err.Error())
	}
	// Empty without HOME: then only the draft had a path, and the stock colours do.
	config, _ := draft.Locate(sys.getenv("XDG_CONFIG_HOME"), sys.getenv("HOME"), "config.json")
	palette := ui.Colours
	if sys.getenv("NO_COLOR") != "" { // https://no-color.org: any value
		palette = ui.NoColours
	}
	farewell, err := sys.run(ui.Options{
		Draft:     path,
		Confirmed: "/etc/pforte/rules.json",
		Config:    config,
		Runner:    privileged.Runner{Sudo: "/usr/bin/sudo", Helper: "/usr/local/libexec/pfortectl"},
		Palette:   palette,
	})
	_, _ = io.WriteString(out, farewell) // also after a failure, it may say how to get back to the previous rules
	switch {
	case errors.Is(err, tea.ErrInterrupted):
		return exitInterrupted
	case err != nil:
		return fail(exitFailed, err.Error())
	}
	return exitOK
}
