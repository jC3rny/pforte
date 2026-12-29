// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/ui"
)

func TestStart(t *testing.T) {
	mac := system{os: "darwin", uid: 501, terminal: true}
	home := map[string]string{"HOME": "/home/user"}
	for name, c := range map[string]struct {
		args   []string
		change func(*system)
		env    map[string]string
		code   int
		out    string
		errOut string
		draft  string
	}{
		"default":       {env: home, draft: "/home/user/.config/pforte/rules.json"},
		"other draft":   {args: []string{"--draft", "/x/y.json"}, draft: "/x/y.json"},
		"joined":        {args: []string{"--draft=/x/y.json"}, draft: "/x/y.json"},
		"empty draft":   {args: []string{"--draft="}, code: exitUsage, errOut: "needs a path"},
		"draft without": {args: []string{"--draft"}, code: exitUsage, errOut: "Usage:"},
		"unknown":       {args: []string{"x"}, code: exitUsage, errOut: "Usage:"},
		"version":       {args: []string{"version"}, change: func(s *system) { s.os = "linux" }, out: "AGPL-3.0-only"},
		"completion":    {args: []string{"completion", "zsh"}, change: func(s *system) { s.os, s.terminal = "linux", false }, out: "compdef _pfortectl pfortectl\n"},
		"other shell":   {args: []string{"completion", "fish"}, code: exitUsage, errOut: "zsh is the only one"},
		"no shell":      {args: []string{"completion"}, code: exitUsage, errOut: "zsh is the only one"},
		"help":          {args: []string{"help"}, change: func(s *system) { s.terminal = false }, out: "--draft <path>"},
		"not macOS":     {change: func(s *system) { s.os = "linux" }, env: home, code: exitFailed, errOut: "works only there"},
		"no terminal":   {change: func(s *system) { s.terminal = false }, env: home, code: exitFailed, errOut: "needs a terminal"},
		"root":          {change: func(s *system) { s.uid = 0 }, env: home, code: exitFailed, errOut: "without sudo"},
		"no home":       {code: exitFailed, errOut: "HOME is not set"},
		"interrupted":   {change: func(s *system) { s.run = fails(tea.ErrInterrupted) }, env: home, code: exitInterrupted, out: "how to repair it"},
		"UI fails":      {change: func(s *system) { s.run = fails(errors.New("broken")) }, env: home, code: exitFailed, out: "how to repair it", errOut: "broken"},
	} {
		t.Run(name, func(t *testing.T) {
			sys := mac
			sys.getenv = func(name string) string { return c.env[name] }
			var got ui.Options
			sys.run = func(o ui.Options) (string, error) { got = o; return "", nil }
			if c.change != nil {
				c.change(&sys)
			}
			var out, errOut bytes.Buffer
			if code := start(c.args, sys, &out, &errOut); code != c.code {
				t.Errorf("exit code %d, want %d", code, c.code)
			}
			if !strings.Contains(out.String(), c.out) || !strings.Contains(errOut.String(), c.errOut) {
				t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
			}
			if got.Draft != c.draft {
				t.Errorf("draft %q, want %q", got.Draft, c.draft)
			}
			if c.draft != "" && c.env != nil && got.Config != filepath.Join(filepath.Dir(c.draft), "config.json") {
				t.Errorf("config file %q", got.Config)
			}
			if c.draft != "" && (got.Runner.Sudo != "/usr/bin/sudo" || got.Runner.Helper != "/usr/local/libexec/pfortectl") {
				t.Errorf("programs %+v", got.Runner)
			}
		})
	}
}

// Every command of the help is offered, and nothing else.
func TestCompletionKnowsTheCommands(t *testing.T) {
	var documented, offered []string
	for _, m := range regexp.MustCompile(`(?m)^  pforte ([a-z]+)`).FindAllStringSubmatch(usage, -1) {
		documented = append(documented, m[1])
	}
	own, _, _ := strings.Cut(zshCompletion, "\n_pfortectl() {")
	for _, m := range regexp.MustCompile(`(?m)^    '([a-z]+):`).FindAllStringSubmatch(own, -1) {
		offered = append(offered, m[1])
	}
	slices.Sort(documented)
	slices.Sort(offered)
	if len(documented) == 0 || !slices.Equal(documented, offered) {
		t.Errorf("the help has %q, the completion offers %q", documented, offered)
	}
	if !strings.Contains(own, "--draft=[") {
		t.Error("the completion does not offer --draft")
	}
}

func TestNoColor(t *testing.T) {
	for value, want := range map[string]ui.Palette{"": ui.Colours, "1": ui.NoColours, "yes": ui.NoColours} {
		env := map[string]string{"HOME": "/home/user", "NO_COLOR": value}
		var got ui.Options
		start(nil, system{os: "darwin", uid: 501, terminal: true, getenv: func(n string) string { return env[n] },
			run: func(o ui.Options) (string, error) { got = o; return "", nil }}, &bytes.Buffer{}, &bytes.Buffer{})
		if got.Palette != want {
			t.Errorf("NO_COLOR=%q gives %v", value, got.Palette)
		}
	}
}

func fails(err error) func(ui.Options) (string, error) {
	return func(ui.Options) (string, error) { return "how to repair it\n", err }
}
