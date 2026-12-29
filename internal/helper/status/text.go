// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package status

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/jC3rny/pforte/internal/helper/report"
)

func writeText(out io.Writer, s report.Status) error {
	var b bytes.Buffer
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("pf: %s", choose(s.PF.Enabled, "enabled", "disabled, no rules are evaluated"))
	line("reference held by pforte: %s", choose(s.PF.HoldsReference, "yes", "no"))
	line("main ruleset evaluates com.apple/*: %s", choose(s.PF.AnchorPoint, "yes", "NO, the rules of pforte have no effect"))
	line("loaded: %s", describe(s))
	if s.ApplyPending {
		line("An apply waits for its confirmation, or was killed. If it was killed, the next apply, boot or refresh rolls it back, off and uninstall empty the anchor.")
	}
	if s.LastApply != nil {
		line("last apply: %s, %s%s", when(s.LastApply.Time), s.LastApply.Outcome, detail(s.LastApply.Reason))
	}
	if len(s.Rules) > 0 {
		// The rule comes last, because the cells of a name cannot be counted without a library.
		line("\n%14s %14s %16s  %s", "evaluations", "packets", "bytes", "rule")
		for _, r := range s.Rules {
			line("%14d %14d %16d  %s", r.Evaluations, r.Packets, r.Bytes, clean(cmp.Or(r.Name, r.ID)))
		}
	}
	if len(s.Hosts) > 0 {
		line("\nresolved addresses")
		for _, h := range s.Hosts {
			var addresses []string
			for _, addr := range h.Addresses {
				addresses = append(addresses, addr.String())
			}
			line("%s (%s ago): %s", h.Name, s.Time.Sub(h.ResolvedAt).Round(time.Minute), strings.Join(addresses, " "))
		}
	}
	if len(s.OtherAnchors) > 0 {
		line("\nother anchors (read-only)")
		for _, a := range s.OtherAnchors {
			line("%s%s", clean(a.Name), detail(a.Problem))
			for _, rule := range a.Rules {
				line("  %s", clean(rule))
			}
		}
	}
	for _, problem := range s.Problems {
		line("Problem: %s", clean(problem))
	}
	_, err := out.Write(b.Bytes())
	return err
}

func describe(s report.Status) string {
	switch {
	case s.SwitchedOff:
		return "nothing, switched off until the next restart"
	case s.Loaded == report.LoadedConfirmed:
		return "the confirmed rules"
	case s.Loaded == report.LoadedNothing && s.HasConfirmed:
		return "nothing, although there are confirmed rules"
	case s.Loaded == report.LoadedNothing:
		return "nothing, there are no confirmed rules"
	case s.Loaded == report.LoadedDifferent:
		return "NOT the confirmed rules"
	default:
		return "unknown"
	}
}

func choose(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

func detail(text string) string {
	if text == "" {
		return ""
	}
	return ": " + clean(text)
}

func when(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") }

// clean keeps text of other programs from controlling the terminal.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) || r == '\t' {
			return r
		}
		return '?'
	}, text)
}
