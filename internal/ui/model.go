// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package ui is the terminal UI of pforte. It edits the draft and shows what pfortectl reports; it
// never changes pf itself and never needs root.
//
// The screen has a header, one table and a message. Questions, forms and the countdown are windows in
// front of the table, see window.go. Everything is made of lines of styled text, and only render in
// line.go turns them into terminal output. It cleans every piece, so nothing can pass on a control
// character from a file or a command. Files are read and written directly in Update: they are small
// and local, and so the screen never shows a state that is not on the disk.
package ui

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/draft"
	"github.com/jC3rny/pforte/internal/ui/privileged"
	"github.com/jC3rny/pforte/internal/ui/text"
)

// Palette says whether the UI may use colours. No information depends on them.
type Palette uint8

const (
	Colours Palette = iota
	NoColours
)

// Options are the resolved settings of the UI.
type Options struct {
	Draft     string // path of the draft
	Confirmed string // path of the confirmed rules
	Config    string // path of the config file, empty for none
	Runner    privileged.Runner
	Palette   Palette
}

// view is what the table shows.
type view uint8

const (
	viewRules view = iota
	viewStatus
	viewAnchors
)

// Model is the state of the UI. It implements tea.Model.
type Model struct {
	options Options
	colours map[string]string
	// Replaced in tests: exec hands the terminal to a command, tick waits, now is the clock.
	exec func(tea.ExecCommand, tea.ExecCallback) tea.Cmd
	tick func(time.Duration, func(time.Time) tea.Msg) tea.Cmd
	now  func() time.Time
	// random fills the ids of new rules. Replaced in tests too.
	random func([]byte) (int, error)

	width, height int

	draft     *draft.File
	set       rules.Set // what is in the draft
	confirmed confirmed

	status    *report.Status // nil until somebody asked
	statusErr error          // why the last question had no answer

	view    view
	list    list
	filter  string
	prompt  *prompt   // nil unless the user types a filter or a command
	pager   pager     // of the views that only show text
	windows []*window // the last one is in front and gets the keys
	message message

	apply     *applying // nil when none is running
	applies   int       // how many pfortectl has got
	deafUntil time.Time // see deaf
	leaving   bool      // quit as soon as the apply has ended
	farewell  string    // how an apply went that nobody has seen the end of
	// rollbackFailed says that the user has closed the window of a failed rollback and no later apply has
	// shown that it is repaired. How to repair it is not kept: only pfortectl knows whether that still holds.
	rollbackFailed bool
}

// confirmed is what is known about the confirmed rules. A file that is missing means no rules.
type confirmed struct {
	set    rules.Set
	exists bool
	err    error // the file is there but cannot be used
}

// New reads the files and returns the UI in its first state.
func New(options Options) *Model {
	m := &Model{options: options, exec: tea.Exec, tick: tea.Tick, now: time.Now, random: rand.Read, draft: draft.New(options.Draft),
		colours: stockColours}
	m.loadConfirmed()
	m.loadDraft()
	if options.Config != "" {
		var err error
		if m.colours, err = readColours(options.Config); err != nil { // no reason not to manage the firewall
			m.message = warning("the stock colours are used, " + filepath.Base(options.Config) + " has a mistake: " + err.Error())
		}
	}
	return m
}

func (m *Model) looks() map[style]string {
	if m.options.Palette == NoColours {
		return withoutColours
	}
	return looks(m.colours)
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.PasteMsg:
		m.paste(msg.Content)
	case statusDone:
		return m, m.received(msg)
	case applyMsg:
		return m, m.applyStep(msg)
	}
	return m, nil
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if key == "ctrl+c" {
		return m.leave()
	}
	// The way back must work at any size and at any time.
	if key == "esc" && m.apply.waiting() {
		return m.applyKey(msg)
	}
	if !m.fits() || m.deaf() {
		return nil // the user does not see what a key would do
	}
	if m.prompting() {
		m.message = message{}
		return m.promptKey(msg)
	}
	if w := m.top(); w != nil {
		return m.windowKey(w, msg)
	}
	m.message = message{}
	if m.quitKey(key) {
		return nil
	}
	switch key {
	case "1":
		m.show(viewRules)
	case "2":
		m.show(viewStatus)
	case "3":
		m.show(viewAnchors)
	case "?":
		m.openHelp()
	case "r":
		return m.askStatus(byKey)
	default:
		m.viewKey(key)
	}
	return nil
}

func (m *Model) viewKey(key string) {
	switch m.view {
	case viewRules:
		m.rulesKey(key)
		return
	case viewStatus:
		m.pager.key(key, len(m.statusLines()), m.viewHeight()-2)
	case viewAnchors:
		m.pager.key(key, len(m.anchorLines()), m.viewHeight()-2)
	}
	if key == "esc" {
		m.show(viewRules)
	}
}

func (m *Model) paste(content string) {
	switch w := m.top(); {
	case !m.fits() || m.deaf():
	case m.prompting():
		m.prompt.input.insert(content)
		m.typed()
	case w != nil && w.paste != nil:
		w.paste(content)
	}
}

func (m *Model) show(v view) { m.view, m.pager = v, pager{} }

// leave quits, but first ends an apply: the second ctrl+c does not wait for it any more.
func (m *Model) leave() tea.Cmd {
	if m.leaving || !m.apply.busy() {
		return tea.Quit
	}
	m.leaving = true
	if m.apply.waiting() {
		m.apply.undo()
	}
	return nil
}

// Farewell is what the user must still be able to read after the UI has ended: how an apply went that
// nobody has seen the end of, or what a window says that must not be lost. It is clean text, or empty.
func (m *Model) Farewell() string {
	words := m.farewell
	helper := "sudo " + m.options.Runner.Helper
	switch {
	case !m.apply.running():
	case m.apply.phase == saving:
		words = "pforte ended before pfortectl has answered to your yes. The new rules are probably confirmed and active. Check it with:\n  " +
			helper + " status\nThis takes all rules of pforte out of pf until the next restart:\n  " + helper + " off"
	default:
		words = "pforte ended during an apply. pfortectl brings the previous rules back. See how it went with:\n  " + helper + " status"
	}
	stuck := slices.IndexFunc(m.windows, func(w *window) bool { return w.farewell != "" })
	switch {
	case stuck >= 0:
		words = m.windows[stuck].farewell
	case m.rollbackFailed:
		words += "\n\nThe rollback of an earlier apply failed. See whether something is left to repair with:\n  " + helper + " status"
	}
	if words = strings.Trim(words, "\n"); words == "" {
		return ""
	}
	width := min(max(m.width, minWidth), 100) // as wide as the smallest terminal, so that a command stays in one line
	return strings.Join(text.Wrap(words, width), "\n") + "\n"
}

func (m *Model) loadConfirmed() {
	m.confirmed = confirmed{}
	// Bounded: the file belongs to root and pfortectl writes at most this much.
	info, err := os.Stat(m.options.Confirmed)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return
	case err == nil && (!info.Mode().IsRegular() || info.Size() > rules.MaxFileBytes):
		err = errors.New("it is not a regular file of the expected size")
	}
	var data []byte
	if err == nil {
		data, err = os.ReadFile(m.options.Confirmed)
	}
	if err == nil {
		m.confirmed.set, err = rules.Decode(data)
	}
	m.confirmed.exists, m.confirmed.err = err == nil, err
}

// loadDraft reads the draft and asks when there is none, or none that can be used.
func (m *Model) loadDraft() {
	set, err := m.draft.Load()
	m.use(set)
	switch {
	case err == nil:
	case errors.Is(err, draft.ErrMissing):
		if m.confirmed.exists {
			m.open(m.firstStart())
		}
	default:
		m.open(m.brokenDraft(err))
	}
}

// accept saves next as the new draft. Only then it becomes the state of the UI, so on false nothing
// has changed and the user sees why.
func (m *Model) accept(next rules.Set) bool {
	err := m.draft.Save(next)
	switch {
	case err == nil:
		m.use(next)
		return true
	case errors.Is(err, draft.ErrChanged):
		m.open(m.conflict(next))
	default:
		m.fail("The draft was not saved: " + err.Error())
	}
	return false
}

// newID makes the id of a new rule. pf and the difference know a rule by it, so it must not be the one of
// a rule that has just been deleted from the draft but is still confirmed.
func (m *Model) newID() rules.ID {
	taken := slices.Concat(m.set.Rules, m.confirmed.set.Rules)
	for {
		var raw [4]byte
		_, _ = m.random(raw[:]) // crypto/rand does not fail
		id, err := rules.ParseID(hex.EncodeToString(raw[:]))
		if err == nil && !slices.ContainsFunc(taken, func(r rules.Rule) bool { return r.ID == id }) {
			return id
		}
	}
}

// difference is what an apply of the draft would change.
func (m *Model) difference() rules.Difference { return rules.Diff(m.confirmed.set, m.set) }

// warn shows what the user should know about the rule at a place of set, if anything.
func (m *Model) warn(set rules.Set, at int) {
	if w, ok := warningAbout(set, at); ok {
		m.message = warning(warningText(w))
	}
}

// warningAbout picks the one warning for which there is room. That a rule has no effect comes first: the
// rule itself, then one below it that it has just taken the traffic from.
func warningAbout(set rules.Set, at int) (rules.Warning, bool) {
	id := set.Rules[at].ID
	warnings := rules.Warnings(set)
	for _, fits := range []func(rules.Warning) bool{
		func(w rules.Warning) bool { return w.Order() && w.Rule == id },
		func(w rules.Warning) bool { return w.Order() && w.By == id },
		func(w rules.Warning) bool { return w.Rule == id },
	} {
		if i := slices.IndexFunc(warnings, fits); i >= 0 {
			return warnings[i], true
		}
	}
	return rules.Warning{}, false
}

// warningText adds the way out, where there is one in the UI.
func warningText(w rules.Warning) string {
	if w.Order() {
		return w.String() + ". Move it up with K."
	}
	return w.String()
}
