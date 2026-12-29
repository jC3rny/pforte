// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The completion script is written by hand and belongs to pforte. This keeps it equal to the commands:
// the same names, and for each the same flags and arguments. The hidden command must not be offered.
func TestCompletionKnowsTheCommands(t *testing.T) {
	script, err := os.ReadFile("../pforte/completion.zsh")
	if err != nil {
		t.Fatal(err)
	}
	_, helper, ok := strings.Cut(string(script), "\n_pfortectl() {\n")
	if !ok {
		t.Fatal("the script has no function _pfortectl")
	}

	want := map[string]string{"help": "[] 0"}
	for _, c := range commands {
		if c.hidden {
			continue
		}
		flags := []string{}
		for _, f := range c.flags {
			if f.value != "" {
				flags = append(flags, f.name+"=")
			} else {
				flags = append(flags, f.name)
			}
		}
		slices.Sort(flags)
		want[c.name] = fmt.Sprint(flags, " ", len(c.args))
	}

	got := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^    '([a-z-]+):`).FindAllStringSubmatch(helper, -1) {
		got[m[1]] = "[] 0"
	}
	for _, m := range regexp.MustCompile(`(?ms)^        ([a-z-]+)\)\n(.*?)^          ;;`).FindAllStringSubmatch(helper, -1) {
		if _, offered := got[m[1]]; !offered {
			t.Errorf("the script completes %q, but does not offer it", m[1])
		}
		flags := []string{}
		for _, f := range regexp.MustCompile(`'(--[a-z0-9-]+=?)\[`).FindAllStringSubmatch(m[2], -1) {
			flags = append(flags, f[1])
		}
		slices.Sort(flags)
		got[m[1]] = fmt.Sprint(flags, " ", len(regexp.MustCompile(`'[0-9]+:`).FindAllString(m[2], -1)))
	}

	for name := range want {
		if got[name] != want[name] {
			t.Errorf("%s: the program has flags and number of arguments %s, the script %q", name, want[name], got[name])
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("the script offers %q, which is not a public command", name)
		}
	}
}
