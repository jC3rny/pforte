// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"fmt"
	"strings"

	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/text"
)

// openDetail shows every field of a rule in full length.
func (m *Model) openDetail(at int) {
	set := m.set // the window shows what the user has opened
	m.open(&window{
		title: "<" + set.Rules[at].Title() + ">", width: 64, focus: noFocus,
		lines: func(width int) []line { return detailLines(set, at, width) },
		choices: []choice{
			{"e", "edit", act(func() { m.openForm(at) })},
			closeChoice,
		},
	})
}

func detailLines(set rules.Set, at, width int) []line {
	const name = 12
	r := set.Rules[at]
	out := []line{{}}
	add := func(title, value string, look style) {
		for i, part := range text.Wrap(value, width-name) {
			if i > 0 {
				title = ""
			}
			out = append(out, line{{text.Fit(title, name), quiet}, {part, look}})
		}
	}
	add("Place", fmt.Sprintf("%d of %d, the first matching rule wins", at+1, len(set.Rules)), plain)
	add("Id", r.ID.String(), plain)
	add("State", r.State.String(), plain)
	add("Direction", r.Direction.String()+", "+r.Action.String(), plain)
	add("Remote", rules.FormatRemote(r.Remote), plain)
	add("Ports", service(r), plain)
	add("Log", r.Log.String(), plain)
	if note := r.Note.String(); note != "" {
		add("Note", note, plain)
	}
	for _, w := range rules.Warnings(set) {
		if w.Rule == r.ID {
			out = append(append(out, line{}), wrapped(caution, "Warning: "+warningText(w), width)...)
		}
	}
	return out
}

// service is protocol, ports and interface, for example "tcp 22 on en0".
func service(r rules.Rule) string {
	parts := []string{r.Protocol.String()}
	if r.Protocol == rules.TCP || r.Protocol == rules.UDP {
		parts = append(parts, rules.FormatPorts(r.Ports))
	}
	if r.Interface.IsAny() {
		return strings.Join(append(parts, "on any interface"), " ")
	}
	return strings.Join(append(parts, "on", r.Interface.String()), " ")
}
