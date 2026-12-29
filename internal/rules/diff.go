// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import "slices"

// Difference is what turns the confirmed rules into the draft. A rule is recognised by its id, so a
// new id shows as one rule removed and one added, and a new name as a change. A rule can be both changed and moved.
type Difference struct {
	Added   []Rule   // in the order of the draft
	Removed []Rule   // in the order of the confirmed rules
	Changed []Change // in the order of the draft
	Moved   []Move   // in the order of the draft
}

// Change is a rule that is in both sets with different content.
type Change struct {
	Before, After Rule
	Fields        []Field // what differs, in the order of the model
}

// Move is a rule whose place among the rules common to both sets changed. Positions are indexes into
// Set.Rules. Only the smallest number of rules that explains the new order is listed.
type Move struct {
	ID       ID
	From, To int
}

// Empty reports whether the sets are the same.
func (d Difference) Empty() bool {
	return len(d.Added)+len(d.Removed)+len(d.Changed)+len(d.Moved) == 0
}

// OnlyLabels reports whether nothing but names and notes differs, so that pf has nothing new to do.
func (d Difference) OnlyLabels() bool {
	return len(d.Added)+len(d.Removed)+len(d.Moved) == 0 && len(d.Changed) > 0 &&
		!slices.ContainsFunc(d.Changed, func(c Change) bool {
			return slices.ContainsFunc(c.Fields, func(f Field) bool { return f != FieldName && f != FieldNote })
		})
}

// Diff compares two valid sets.
func Diff(confirmed, draft Set) Difference {
	var d Difference
	before := positions(confirmed)
	after := positions(draft)
	for _, r := range confirmed.Rules {
		if _, ok := after[r.ID]; !ok {
			d.Removed = append(d.Removed, r)
		}
	}
	var common []Move
	for to, r := range draft.Rules {
		from, ok := before[r.ID]
		if !ok {
			d.Added = append(d.Added, r)
			continue
		}
		common = append(common, Move{r.ID, from, to})
		if old := confirmed.Rules[from]; !old.Equal(r) {
			d.Changed = append(d.Changed, Change{old, r, changedFields(old, r)})
		}
	}
	d.Moved = moved(common)
	return d
}

func positions(s Set) map[ID]int {
	at := make(map[ID]int, len(s.Rules))
	for i, r := range s.Rules {
		at[r.ID] = i
	}
	return at
}

// moved keeps the longest run of rules that are still in their old relative order (the longest
// increasing subsequence of From) and returns the others.
func moved(common []Move) []Move {
	length := make([]int, len(common)) // of the longest kept run that ends here
	previous := make([]int, len(common))
	best := -1
	for i := range common {
		length[i], previous[i] = 1, -1
		for j := range i {
			if common[j].From < common[i].From && length[j]+1 > length[i] {
				length[i], previous[i] = length[j]+1, j
			}
		}
		if best < 0 || length[i] > length[best] {
			best = i
		}
	}
	kept := map[ID]bool{}
	for i := best; i >= 0; i = previous[i] {
		kept[common[i].ID] = true
	}
	return slices.DeleteFunc(common, func(m Move) bool { return kept[m.ID] })
}

func changedFields(a, b Rule) []Field {
	var fields []Field
	for _, f := range []struct {
		field Field
		same  bool
	}{
		{FieldID, a.ID == b.ID},
		{FieldName, a.Name == b.Name},
		{FieldDirection, a.Direction == b.Direction},
		{FieldAction, a.Action == b.Action},
		{FieldState, a.State == b.State},
		{FieldProtocol, a.Protocol == b.Protocol},
		{FieldRemote, slices.Equal(a.Remote, b.Remote)},
		{FieldPorts, slices.Equal(a.Ports, b.Ports)},
		{FieldInterface, a.Interface == b.Interface},
		{FieldLog, a.Log == b.Log},
		{FieldNote, a.Note == b.Note},
	} {
		if !f.same {
			fields = append(fields, f.field)
		}
	}
	return fields
}
