// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/privileged"
	"github.com/jC3rny/pforte/internal/ui/text"
)

// phase of an apply. Only in question an answer can keep the rules.
type phase uint8

const (
	asking   phase = iota // whether sudo remembers the password
	handover              // the terminal goes to sudo, from the decision to its return
	loading               // pfortectl checks and loads the rules
	question              // the countdown runs
	saving                // the user said yes
	undoing               // the user said no, or leaves
)

// applying is one apply, from OK to its end. pfortectl decides everything: it runs the countdown, and
// without a yes from here it brings the previous rules back, also when this program is gone.
type applying struct {
	draft, hash string // what pfortectl gets: a path and the hash of what the user has reviewed
	set         rules.Set
	window      *window

	phase    phase
	password bool // the user had to give it
	session  *privileged.Session
	messages []message    // of pfortectl
	stuck    report.Event // how to repair a failed rollback
	timer    timer
	answer   input
	hint     string
}

// running reports whether pfortectl works on it.
func (a *applying) running() bool { return a != nil && a.session != nil }

// busy reports whether it has to be waited for before the UI ends.
func (a *applying) busy() bool { return a.running() || a != nil && a.phase == handover }

// waiting reports whether esc stops it.
func (a *applying) waiting() bool { return a != nil && (a.phase == loading || a.phase == question) }

// undo brings the previous rules back. pfortectl hears the same as when this program dies.
func (a *applying) undo() {
	a.phase = undoing
	a.session.Reject()
}

// applyMsg is a step of an apply. Those of one that has ended are ignored.
type applyMsg struct {
	apply *applying
	step  any
}

type (
	sudoAnswered  struct{ err error } // nil when sudo works without a password
	passwordGiven struct{ err error }
	eventCame     struct{ report.Event }
	applyEnded    struct{ privileged.End }
	timePassed    struct{}
)

// startApply is the OK in the window with the changes. The hash is that of the bytes the difference was
// made from, so pfortectl refuses a draft that changes after this check.
func (m *Model) startApply() tea.Cmd {
	if err := m.options.Runner.Compatible(); err != nil {
		m.fail(err.Error())
		return nil
	}
	if m.draft.Changed() {
		// The user has to see the new difference first, and a second enter was meant for the old one.
		if w := m.applyWindow(); w != nil {
			w.focus = applyCancel
			m.interrupt(w)
		}
		return nil
	}
	path, err := m.draft.Resolve()
	if err != nil {
		m.fail(err.Error())
		return nil
	}
	a := &applying{draft: path, hash: m.draft.SHA256(), set: m.set}
	a.window = &window{title: "<Apply>", width: 70,
		lines: a.lines,
		foot:  func(width int) []line { return a.foot(width, m.now()) },
		cursor: func(int) (int, int, bool) {
			p := m.place(a.window)
			return len(askYes) + a.answer.at, p.shown + len(p.foot) - belowAnswer - 1, a.phase == question
		},
		keys: func(msg tea.KeyPressMsg) (tea.Cmd, bool) {
			if slices.Contains(scrollKeys, msg.String()) {
				return nil, false // the window scrolls, and the answer stays as it is
			}
			return m.applyKey(msg), true
		},
	}
	a.window.small = func() string { return a.smallHint(m.now()) }
	m.apply, m.farewell = a, ""
	m.open(a.window)
	return m.askSudo()
}

func (m *Model) askSudo() tea.Cmd {
	a := m.apply
	return func() tea.Msg { return applyMsg{a, sudoAnswered{m.options.Runner.Remembers()}} }
}

func (m *Model) nextEvent() tea.Cmd {
	a := m.apply
	return func() tea.Msg {
		if e, ok := a.session.Next(); ok {
			return applyMsg{a, eventCame{e}}
		}
		return applyMsg{a, applyEnded{a.session.End()}}
	}
}

func (m *Model) countdown() tea.Cmd {
	a := m.apply
	return m.tick(200*time.Millisecond, func(time.Time) tea.Msg { return applyMsg{a, timePassed{}} })
}

func (m *Model) applyStep(msg applyMsg) tea.Cmd {
	a := m.apply
	if msg.apply != a {
		return nil
	}
	switch step := msg.step.(type) {
	case sudoAnswered:
		switch {
		case step.err == nil:
			return m.startSession()
		case !a.password:
			// sudo asks in the terminal itself, so the password never comes near this program.
			a.phase = handover
			run := m.options.Runner.Password()
			return m.exec(run, func(err error) tea.Msg { return applyMsg{a, passwordGiven{err}} })
		default:
			// It was right, but sudo does not remember it. So everything happens in the terminal.
			a.phase = handover
			m.applies++
			run := m.options.Runner.Apply(a.draft, a.hash)
			return m.exec(run, func(err error) tea.Msg { return applyMsg{a, applyEnded{run.End}} })
		}
	case passwordGiven:
		if step.err != nil {
			return m.applied(privileged.End{Outcome: privileged.NoPassword, Printed: step.err.Error()})
		}
		if m.leaving {
			return tea.Quit // nothing has been started
		}
		a.password, a.phase = true, asking
		return m.askSudo()
	case eventCame:
		return m.applyEvent(step.Event)
	case applyEnded:
		return m.applied(step.End)
	case timePassed:
		if a.phase == question {
			return m.countdown()
		}
	}
	return nil
}

func (m *Model) startSession() tea.Cmd {
	session, err := m.options.Runner.Start(m.apply.draft, m.apply.hash)
	if err != nil {
		return m.applied(privileged.End{Outcome: privileged.NotStarted, Printed: err.Error()})
	}
	m.applies++
	m.apply.session, m.apply.phase = session, loading
	return m.nextEvent()
}

func (m *Model) applyEvent(e report.Event) tea.Cmd {
	a := m.apply
	switch e.Kind {
	case report.EventMessage:
		// The window with the changes has shown these already.
		if !slices.ContainsFunc(rules.Warnings(a.set), func(w rules.Warning) bool { return e.Text == "Warning: "+w.String() }) {
			a.messages = append(a.messages, message{e.Text, caution})
		}
	case report.EventAlert:
		a.messages = slices.Insert(a.messages, 0, message{e.Text, bad})
	case report.EventStuck:
		a.stuck = e
	case report.EventQuestion:
		m.rollbackFailed = false // before it loads rules, pfortectl rolls an earlier apply back or stops
		if a.phase != loading {
			break // rejected before it came
		}
		a.phase, a.timer = question, newTimer(e, m.now())
		a.window.title, a.window.pager = "Confirm new rules", pager{}
		m.deafUntil = m.now().Add(settle)
		return tea.Batch(m.nextEvent(), m.countdown())
	}
	return m.nextEvent()
}

// applyKey has the only way to keep the rules: yes, typed into the window of the countdown, and enter.
func (m *Model) applyKey(msg tea.KeyPressMsg) tea.Cmd {
	a := m.apply
	key := msg.String()
	switch {
	case key == "esc" && a.phase == asking:
		m.close(a.window)
		m.apply = nil
		m.message = warning("stopped, nothing was changed.")
	case key == "esc" && a.waiting():
		a.undo()
	case a.phase != question || a.timer.remaining(m.now()) == 0:
	case key == "enter":
		if strings.TrimSpace(a.answer.String()) != "yes" {
			a.hint = "Only the word yes keeps the rules."
			break
		}
		a.phase = saving
		a.session.Confirm()
	case msg.Text == "" || len(a.answer.runes) < 20:
		a.hint = ""
		a.answer.press(msg)
	}
	return nil
}

// applied shows how it ended: a success below the table, everything the user did not want in a window.
func (m *Model) applied(end privileged.End) tea.Cmd {
	a := m.apply
	undone := a.phase == undoing
	m.close(a.window)
	m.apply = nil
	if m.top() != nil { // it has waited behind the apply
		m.deafUntil = m.now().Add(settle)
	}
	m.loadConfirmed()
	m.status, m.statusErr = nil, nil // whatever was known about pf is old now
	m.show(viewRules)

	words := end.Outcome.String()
	for _, said := range a.messages {
		words += "\n" + said.text
	}
	if end.Outcome == privileged.Confirmed || end.Outcome == privileged.RolledBack {
		m.rollbackFailed = false // as with the question, which an apply in the terminal does not report
	}
	if m.leaving && end.Outcome != privileged.Stuck {
		m.farewell = words + "\n" + end.Printed
		return tea.Quit
	}
	m.leaving = false
	wanted := end.Outcome == privileged.Confirmed || end.Outcome == privileged.RolledBack && undone
	short := strings.ReplaceAll(words, "\n", " ")
	switch {
	case end.Outcome == privileged.Stuck:
		m.interrupt(m.stuck(a.stuck, end.Printed))
	case wanted && len(text.Wrap(short, m.width-2)) <= messageHeight:
		m.message = message{short, good}
		if undone {
			m.message.style = caution
		}
	case wanted:
		m.interrupt(tell(end.Outcome.Title(), plain, words, closeChoice))
	default:
		if end.Printed != "" {
			words += "\n\n" + end.Printed
		}
		m.interrupt(tell(end.Outcome.Title(), alarm, words, closeChoice))
	}
	return m.askStatus(afterApply)
}
