// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"fmt"
	"strings"
)

// Field names a field as it is spelled in JSON.
type Field string

const (
	FieldVersion   Field = "version"
	FieldRules     Field = "rules"
	FieldID        Field = "id"
	FieldName      Field = "name"
	FieldDirection Field = "direction"
	FieldAction    Field = "action"
	FieldState     Field = "state"
	FieldProtocol  Field = "protocol"
	FieldRemote    Field = "remote"
	FieldPorts     Field = "ports"
	FieldInterface Field = "interface"
	FieldLog       Field = "log"
	FieldNote      Field = "note"
)

// RuleFields returns the fields of a rule in the order of the model.
func RuleFields() []Field {
	return []Field{FieldID, FieldName, FieldDirection, FieldAction, FieldState, FieldProtocol, FieldRemote,
		FieldPorts, FieldInterface, FieldLog, FieldNote}
}

// FieldError is one thing that is wrong. Its message never repeats unchecked input.
type FieldError struct {
	Rule    int   // number of the rule from 1, 0 for the file as a whole
	ID      ID    // id of the rule, zero when the id itself is invalid
	Name    Name  // name of the rule, zero when it has none or it is invalid
	Field   Field // empty when no single known field is to blame
	Item    int   // number of the list entry from 1, 0 for the field as a whole
	Message string
}

func (e FieldError) Error() string {
	var where []string
	switch {
	case e.Rule > 0 && (e.ID != ID{} || e.Name != Name{}):
		where = append(where, fmt.Sprintf("rule %d (%s)", e.Rule, label(e.ID, e.Name)))
	case e.Rule > 0:
		where = append(where, fmt.Sprintf("rule %d", e.Rule))
	}
	if e.Field != "" {
		where = append(where, string(e.Field))
	}
	if e.Item > 0 {
		where = append(where, fmt.Sprintf("entry %d", e.Item))
	}
	if len(where) == 0 {
		return e.Message
	}
	return strings.Join(where, ", ") + ": " + e.Message
}

// Errors is everything that is wrong with a rule set, in the order of the file. Decode, Validate and
// CheckRule return it as their error; errors.As gives access to the entries.
type Errors []FieldError

func (e Errors) Error() string {
	lines := make([]string, len(e))
	for i, entry := range e {
		lines[i] = entry.Error()
	}
	return strings.Join(lines, "\n")
}

// orNil avoids the typed nil that is not equal to a nil error.
func (e Errors) orNil() error {
	if len(e) == 0 {
		return nil
	}
	return e
}

// CheckRule checks what the Parse functions cannot see: required fields and how fields fit together.
// The errors have Rule 0, the position in a set is not known here.
func CheckRule(r Rule) error { return checkRule(0, r, nil).orNil() }

// Validate checks a whole set: every rule as CheckRule does, unique ids and the number of rules.
func Validate(s Set) error {
	if len(s.Rules) > MaxRules {
		return Errors{tooManyRules()}
	}
	var errs Errors
	for i, r := range s.Rules {
		errs = append(errs, checkRule(i+1, r, nil)...)
	}
	return append(errs, duplicateIDs(s.Rules)...).orNil()
}

func tooManyRules() FieldError {
	return FieldError{Field: FieldRules, Message: fmt.Sprintf("must have at most %d rules", MaxRules)}
}

func duplicateIDs(list []Rule) Errors {
	var errs Errors
	first := map[ID]int{}
	for i, r := range list {
		if r.ID == (ID{}) {
			continue
		}
		if n, ok := first[r.ID]; ok {
			errs = append(errs, FieldError{Rule: i + 1, ID: r.ID, Name: r.Name, Field: FieldID,
				Message: fmt.Sprintf("is already used by rule %d", n)})
			continue
		}
		first[r.ID] = i + 1
	}
	return errs
}

// checkRule skips the fields in failed: they already have an error of their own.
func checkRule(n int, r Rule, failed map[Field]bool) Errors {
	var errs Errors
	check := func(ok bool, field Field, message string) {
		if !ok && !failed[field] {
			errs = append(errs, FieldError{Rule: n, ID: r.ID, Name: r.Name, Field: field, Message: message})
		}
	}
	check(r.ID != ID{}, FieldID, "is required")
	check(directions.has(r.Direction), FieldDirection, "is required")
	check(actions.has(r.Action), FieldAction, "is required")
	check(states.has(r.State), FieldState, "has an unknown value")
	check(protocols.has(r.Protocol), FieldProtocol, "has an unknown value")
	check(logs.has(r.Log), FieldLog, "has an unknown value")
	check(len(r.Remote) <= MaxRemotes, FieldRemote, fmt.Sprintf("must have at most %d entries", MaxRemotes))
	check(len(r.Ports) <= MaxPorts, FieldPorts, fmt.Sprintf("must have at most %d entries", MaxPorts))
	check(len(r.Ports) == 0 || r.Protocol.HasPorts() || failed[FieldProtocol], FieldPorts,
		"are only possible with protocol tcp or udp")
	for i, t := range r.Remote {
		if t == (Target{}) {
			errs = append(errs, FieldError{Rule: n, ID: r.ID, Name: r.Name, Field: FieldRemote, Item: i + 1, Message: "is empty"})
		}
	}
	for i, p := range r.Ports {
		if p == (PortRange{}) {
			errs = append(errs, FieldError{Rule: n, ID: r.ID, Name: r.Name, Field: FieldPorts, Item: i + 1, Message: "is empty"})
		}
	}
	return errs
}
