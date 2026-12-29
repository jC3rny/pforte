// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/ui/text"
)

// statusDone is the answer of pfortectl status.
type statusDone struct {
	source  source
	applies int // those started when the user asked
	report  report.Status
	err     error
}

// source says who wanted the status and how it was asked for.
type source uint8

const (
	afterApply source = iota // nobody asked, so a failure is no news
	byKey                    // without the terminal, sudo may need the password
	byHandover               // sudo had the terminal
)

// askStatus runs pfortectl status without the terminal, which works when sudo remembers the password.
func (m *Model) askStatus(from source) tea.Cmd {
	if err := m.options.Runner.Installed(); err != nil {
		if from != afterApply {
			m.received(statusDone{source: byHandover, applies: m.applies, err: err})
		}
		return nil
	}
	applies := m.applies
	return func() tea.Msg {
		got, err := m.options.Runner.QuietStatus()
		return statusDone{from, applies, got, err}
	}
}

func (m *Model) received(done statusDone) tea.Cmd {
	switch {
	case m.apply == nil && done.applies != m.applies:
		// Older than an apply that has ended since. That one has asked again, and the user does something
		// else by now, so the terminal is not taken either.
	case done.err == nil:
		m.status, m.statusErr, m.pager = &done.report, nil, pager{}
		if done.source != afterApply {
			m.message = success("The state of pf is as of " + clock(done.report.Time) + ".")
		}
	case done.source == afterApply:
	case m.apply != nil:
		// The screen and the terminal belong to the apply. After it the state is read again anyway.
		m.message = warning("the state of pf was not read, because an apply is running.")
	case done.source == byKey:
		// Whatever the reason was: with the terminal sudo can ask, and the user sees what is wrong.
		run := m.options.Runner.Status()
		return m.exec(run, func(err error) tea.Msg { return statusDone{byHandover, done.applies, run.Report, err} })
	default:
		m.statusErr, m.pager = done.err, pager{}
		m.interrupt(problemWindow("The state of pf could not be read:\n" + indent(done.err.Error())))
	}
	return nil
}

// statusIntro says why there is no report, or how old the one below is.
func (m *Model) statusIntro() []line {
	var out []line
	if m.statusErr != nil {
		out = append(out, wrapped(bad, " Error: there is no new report:\n"+indent(m.statusErr.Error()), m.textWidth())...)
		out = append(out, styled(plain, " Press r to try again."), line{})
	}
	if m.status == nil {
		return append(out, lines(plain, " The state of pf is not known. Only root can read it.", "",
			" Press r to ask pfortectl. sudo may ask for your password.")...)
	}
	return append(out, styled(plain, " As of "+clock(m.status.Time)+". Press r to ask again."), line{})
}

func (m *Model) statusLines() []line {
	out := m.statusIntro()
	s := m.status
	if s == nil {
		return out
	}
	add := func(st style, format string, args ...any) {
		out = append(out, wrapped(st, fmt.Sprintf(format, args...), m.textWidth())...)
	}
	check := func(ok bool, name, yes, no string) {
		if ok {
			add(plain, " %-22s %s", name, yes)
		} else {
			add(caution, " %-22s %s", name, no)
		}
	}
	check(s.PF.Enabled, "pf", "on", "off, no rules are evaluated")
	check(s.PF.HoldsReference, "kept on by pforte", "yes", "no")
	check(s.PF.AnchorPoint, "anchor com.apple/*", "evaluated", "NOT evaluated, the rules of pforte have no effect")
	check(s.Loaded == report.LoadedConfirmed, "loaded", "the confirmed rules", loaded(s))
	if s.ApplyPending {
		add(caution, " An apply waits for its confirmation, or was killed. If it was killed, the next apply, boot or refresh rolls it back, off and uninstall empty the anchor.")
	}
	if last := s.LastApply; last != nil {
		add(plain, " %-22s %s %s %s", "last apply", clock(last.Time), strings.ReplaceAll(text.Clean(string(last.Outcome)), "_", " "), text.Clean(last.Reason))
	}
	for _, problem := range s.Problems {
		add(bad, " Problem: %s", text.Clean(problem))
	}
	if len(s.Rules) > 0 {
		add(strong, "\n Counters since the rules were loaded")
		add(strong, " %-29s %14s %14s %16s", "rule", "evaluations", "packets", "bytes")
		for _, r := range s.Rules {
			add(plain, " %s %14d %14d %16d", text.Fit(cmp.Or(r.Name, r.ID), 29), r.Evaluations, r.Packets, r.Bytes)
		}
	}
	if len(s.Hosts) > 0 {
		add(strong, "\n Addresses of host names")
		for _, h := range s.Hosts {
			var addresses []string
			for _, a := range h.Addresses {
				addresses = append(addresses, a.String())
			}
			add(plain, " %s (%s old)", text.Clean(h.Name), s.Time.Sub(h.ResolvedAt).Round(time.Minute))
			add(plain, "   %s", text.Clean(strings.Join(addresses, " ")))
		}
	}
	return out
}

func loaded(s *report.Status) string {
	switch {
	case s.SwitchedOff:
		return "nothing, switched off until the next restart"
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

func (m *Model) anchorLines() []line {
	out := m.statusIntro()
	if m.status == nil {
		return out
	}
	if len(m.status.OtherAnchors) == 0 {
		return append(out, styled(plain, " There are no other anchors."))
	}
	add := func(st style, s string) { out = append(out, wrapped(st, s, m.textWidth())...) }
	add(plain, " Rules of other software, read-only.")
	for _, a := range m.status.OtherAnchors {
		out = append(out, line{})
		add(strong, " "+text.Clean(a.Name))
		if a.Problem != "" {
			add(bad, "   Problem: "+text.Clean(a.Problem))
		} else if len(a.Rules) == 0 {
			add(plain, "   (no rules)")
		}
		for _, rule := range a.Rules {
			add(plain, "   "+text.Clean(rule))
		}
	}
	return out
}

func clock(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") }
