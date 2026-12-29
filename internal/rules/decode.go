// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"fmt"
)

// maxErrors bounds the report about a file that is not a rule file at all.
const maxErrors = 100

// Decode reads rules.json strictly and validates it. On failure the error is of type Errors and the
// set is empty. Errors never repeat unchecked content of the file, they give line and rule numbers.
func Decode(data []byte) (Set, error) {
	if len(data) > MaxFileBytes {
		return Set{}, Errors{{Message: fmt.Sprintf("the file must have at most %d bytes", MaxFileBytes)}}
	}
	root, err := parseJSON(data)
	if err != nil {
		return Set{}, Errors{{Message: err.Error()}}
	}
	set, errs := decodeFile(root)
	if len(errs) > maxErrors {
		errs = append(errs[:maxErrors:maxErrors], FieldError{Message: "more errors follow"})
	}
	if len(errs) > 0 {
		return Set{}, errs
	}
	return set, nil
}

func decodeFile(root node) (Set, Errors) {
	if root.kind != kindObject {
		return Set{}, Errors{{Message: "the file must hold " + string(kindObject)}}
	}
	var set Set
	var errs Errors
	seen := map[Field]bool{}
	for _, m := range root.members {
		field := Field(m.key)
		switch {
		case field != FieldVersion && field != FieldRules:
			errs = append(errs, unknownField(m.line))
			continue
		case seen[field]:
			errs = append(errs, repeatedField(field, m.line))
			continue
		}
		seen[field] = true
		switch {
		case field == FieldVersion && (m.value.kind != kindNumber || m.value.text != fmt.Sprint(Version)):
			errs = append(errs, FieldError{Field: field,
				Message: fmt.Sprintf("must be the number %d, other versions are not supported", Version)})
		case field == FieldRules:
			var ruleErrs Errors
			set.Rules, ruleErrs = decodeRules(m.value)
			errs = append(errs, ruleErrs...)
		}
	}
	for _, field := range []Field{FieldVersion, FieldRules} {
		if !seen[field] {
			errs = append(errs, FieldError{Field: field, Message: "is required"})
		}
	}
	return set, errs
}

func decodeRules(value node) ([]Rule, Errors) {
	if value.kind != kindArray {
		return nil, Errors{{Field: FieldRules, Message: "must be " + string(kindArray)}}
	}
	if len(value.items) > MaxRules {
		return nil, Errors{tooManyRules()}
	}
	list := make([]Rule, 0, len(value.items))
	var errs Errors
	for i, item := range value.items {
		rule, ruleErrs := decodeRule(i+1, item)
		list = append(list, rule)
		errs = append(errs, ruleErrs...)
	}
	return list, append(errs, duplicateIDs(list)...)
}

func unknownField(line int) FieldError {
	return FieldError{Message: fmt.Sprintf("unknown field on line %d", line)}
}

func repeatedField(field Field, line int) FieldError {
	return FieldError{Field: field, Message: fmt.Sprintf("is given twice, again on line %d", line)}
}

func decodeRule(n int, value node) (Rule, Errors) {
	if value.kind != kindObject {
		return Rule{}, Errors{{Rule: n, Message: "must be " + string(kindObject)}}
	}
	var r Rule
	var errs Errors
	seen, failed := map[Field]bool{}, map[Field]bool{}
	for _, m := range value.members {
		field := Field(m.key)
		read, known := fieldReaders[field]
		switch {
		case !known:
			errs = append(errs, unknownField(m.line))
			continue
		case seen[field]:
			errs = append(errs, repeatedField(field, m.line))
			continue
		}
		seen[field] = true
		if fieldErrs := read(&r, m.value); len(fieldErrs) > 0 {
			failed[field] = true
			for _, e := range fieldErrs {
				e.Field = field
				errs = append(errs, e)
			}
		}
	}
	errs = append(errs, checkRule(n, r, failed)...)
	for i := range errs {
		errs[i].Rule, errs[i].ID, errs[i].Name = n, r.ID, r.Name
	}
	return r, errs
}

// fieldReaders sets one field of a rule from its JSON value. The errors carry Item and Message only.
var fieldReaders = map[Field]func(*Rule, node) Errors{
	FieldID:        text(ParseID, func(r *Rule) *ID { return &r.ID }),
	FieldName:      text(ParseName, func(r *Rule) *Name { return &r.Name }),
	FieldDirection: text(ParseDirection, func(r *Rule) *Direction { return &r.Direction }),
	FieldAction:    text(ParseAction, func(r *Rule) *Action { return &r.Action }),
	FieldState:     text(ParseState, func(r *Rule) *State { return &r.State }),
	FieldProtocol:  text(ParseProtocol, func(r *Rule) *Protocol { return &r.Protocol }),
	FieldInterface: text(ParseInterface, func(r *Rule) *Interface { return &r.Interface }),
	FieldLog:       text(ParseLog, func(r *Rule) *Log { return &r.Log }),
	FieldNote:      text(ParseNote, func(r *Rule) *Note { return &r.Note }),
	FieldPorts:     list(ParsePortRange, MaxPorts, func(r *Rule) *[]PortRange { return &r.Ports }),
	FieldRemote:    readRemote,
}

func readRemote(r *Rule, value node) Errors {
	if value.kind == kindString && value.text == wordAny {
		return nil
	}
	if value.kind != kindArray {
		return Errors{{Message: `must be "any" or a list of addresses, networks and host names`}}
	}
	return list(ParseTarget, MaxRemotes, func(r *Rule) *[]Target { return &r.Remote })(r, value)
}

func text[T any](parse func(string) (T, error), target func(*Rule) *T) func(*Rule, node) Errors {
	return func(r *Rule, value node) Errors {
		if value.kind != kindString {
			return Errors{{Message: "must be " + string(kindString)}}
		}
		parsed, err := parse(value.text)
		if err != nil {
			return Errors{{Message: err.Error()}}
		}
		*target(r) = parsed
		return nil
	}
}

func list[T any](parse func(string) (T, error), limit int, target func(*Rule) *[]T) func(*Rule, node) Errors {
	return func(r *Rule, value node) Errors {
		switch {
		case value.kind != kindArray:
			return Errors{{Message: "must be a list of strings"}}
		case len(value.items) == 0:
			// Empty could be meant as "nothing", but would match everything.
			return Errors{{Message: "must not be an empty list, leave the field out to match everything"}}
		case len(value.items) > limit:
			return Errors{{Message: fmt.Sprintf("must have at most %d entries", limit)}}
		}
		var errs Errors
		entries := make([]T, 0, len(value.items))
		for i, item := range value.items {
			if item.kind != kindString {
				errs = append(errs, FieldError{Item: i + 1, Message: "must be " + string(kindString)})
				continue
			}
			entry, err := parse(item.text)
			if err != nil {
				errs = append(errs, FieldError{Item: i + 1, Message: err.Error()})
				continue
			}
			entries = append(entries, entry)
		}
		*target(r) = entries
		return errs
	}
}
