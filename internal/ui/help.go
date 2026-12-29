// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"

	"github.com/jC3rny/pforte/internal/notice"
)

const help = `Everywhere
  1 2 3 ?         rules, status, other anchors, this help
  : and a name    the same by name: rules, status, anchors, help, quit
  r               read the state of pf with sudo
  esc             close a window, clear the filter, back to the rules
  :q, ctrl-c      quit. Accepted changes are already saved in the draft
  up down pgup pgdown home end, or j k g G: move and scroll

Rules
  d, enter        show everything about the rule
  a               add a rule at the end
  e               edit the rule
  space           enable or disable the rule
  ctrl-d          delete the rule, after a question
  J K             move the rule down or up. The first matching rule wins,
                  so the table cannot be sorted
  /               show only the rules that contain a text
  A               show what would change, then apply it

Add and edit
  tab, down       next field
  shift-tab, up   previous field
  space, left, right: change a choice
  enter, ctrl-s   save the rule in the draft
  esc             leave without saving
  Lists are separated by commas or spaces, pasted lines work too.

Apply
  + added, - removed, ~ changed, > moved, ! warning
  enter           take the button in brackets, tab changes it
  Nothing is live before OK. sudo asks for your password in the terminal
  when it does not remember it, pforte never sees it. Then the new rules
  are active and the time for the test runs.
  yes, enter      keep the new rules
  esc             bring the previous rules back at once
  up down pgup pgdown: scroll the messages above the time
  The previous rules also come back when the time is over, when pforte
  ends and when the terminal is gone.

Files
  draft           %s
  confirmed rules %s
  root helper     %s

`

func (m *Model) openHelp() {
	content := fmt.Sprintf(help, m.draft.Path(), m.options.Confirmed, m.options.Runner.Helper) + notice.Text("pforte")
	m.open(&window{
		title: "<Help>", width: 80, focus: noFocus,
		lines:   func(width int) []line { return wrapped(plain, content, width) },
		choices: []choice{closeChoice},
	})
}
