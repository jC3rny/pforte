// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/draft"
)

const dialogWidth = 72

// tell is a window with a text and choices that have a key each.
func tell(title string, look style, content string, choices ...choice) *window {
	return &window{title: title, look: look, width: dialogWidth, choices: choices, focus: noFocus,
		lines: func(width int) []line { return append([]line{{}}, wrapped(plain, content, width)...) }}
}

var closeChoice = choice{"esc", "close", nothing}

// fail says that something did not work. It stays until the user closes it.
func (m *Model) fail(problem string) { m.open(problemWindow(problem)) }

func problemWindow(problem string) *window { return tell("<Error>", alarm, problem, closeChoice) }

// ask asks before something that cannot be undone. Enter alone does nothing, and neither does esc.
func (m *Model) ask(title, question, label string, do func()) {
	w := tell(title, plain, question, choice{"", label, act(do)}, choice{"esc", "Cancel", nothing})
	w.focus = 1
	m.open(w)
}

// firstStart is shown when there are confirmed rules but no draft.
func (m *Model) firstStart() *window {
	w := tell("<No draft yet>", plain, fmt.Sprintf("There is no draft yet. It would be %s\n\nThe confirmed rules in %s have %d rules. "+
		"Start from them, or from an empty list? Applying an empty list would remove the confirmed rules.",
		m.draft.Path(), m.options.Confirmed, len(m.confirmed.set.Rules)),
		choice{"c", "copy the confirmed rules", act(func() { m.start(m.confirmed.set) })},
		choice{"n", "empty list", act(func() { m.start(rules.Set{}) })},
		choice{quitCommand, "quit", nothing})
	w.unusable = true
	return w
}

// start saves the first draft. When that fails there is still none, so the question comes back.
func (m *Model) start(set rules.Set) {
	if m.accept(set) {
		m.message = success("The draft is saved in " + m.draft.Path())
		return
	}
	m.openBelow(m.firstStart())
}

// brokenDraft is shown when the draft cannot be used. The file stays as it is until the user decides.
func (m *Model) brokenDraft(err error) *window {
	w := tell("<The draft cannot be used>", alarm, fmt.Sprintf("%s\n\n%s\n\nCorrect the file in an editor and read it again, or start a new draft. "+
		"The old file is kept as a backup beside the new one.", m.draft.Path(), indent(err.Error())),
		choice{"r", "read it again", act(m.loadDraft)},
		choice{"n", "new draft, keep a backup", act(func() {
			if !m.replace(rules.Set{}) {
				m.openBelow(m.brokenDraft(err))
			}
		})},
		choice{quitCommand, "quit", nothing})
	w.unusable = true
	return w
}

// conflict is shown when another program changed the draft since the UI read it. next is what the user
// wanted to save.
func (m *Model) conflict(next rules.Set) *window {
	return tell("<The draft has changed>", plain, fmt.Sprintf("Another program has changed the draft %s\n\nYour last change is not saved. "+
		"Read the file and drop that change, or keep your version? Then the file of the other program is kept as a backup beside it.", m.draft.Path()),
		choice{"r", "read the file", act(func() { m.windows = nil; m.loadDraft() })},
		choice{"o", "keep mine", act(func() {
			if m.replace(next) {
				m.windows = nil // the form, if there was one, is saved
			} else {
				m.openBelow(m.conflict(next))
			}
		})},
		choice{quitCommand, "quit", nothing})
}

// replace saves set over a file that must not be lost.
func (m *Model) replace(set rules.Set) bool {
	backup, err := m.draft.Replace(set)
	if err != nil {
		m.fail(err.Error())
		return false
	}
	m.use(set)
	m.message = success("The draft is saved.")
	if backup != "" {
		m.message = success("The draft is saved. The old file is kept beside it as " + filepath.Base(backup))
	}
	return true
}

// refreshDraft reads the draft again when another program changed it, and says so. It returns false
// when there is no usable draft.
func (m *Model) refreshDraft() bool {
	if !m.draft.Changed() {
		return true
	}
	set, err := m.draft.Load()
	if errors.Is(err, draft.ErrMissing) {
		m.fail("The draft file is gone. The rules on the screen are saved again with your next change.")
		return false
	}
	m.use(set)
	if err != nil {
		m.open(m.brokenDraft(err))
		return false
	}
	m.message = warning("another program has changed the draft, this is the new content.")
	return true
}
