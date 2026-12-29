// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"bytes"
	"encoding/json"
)

type fileJSON struct {
	Version int        `json:"version"`
	Rules   []ruleJSON `json:"rules"`
}

// ruleJSON leaves fields with their default value out.
type ruleJSON struct {
	ID        string   `json:"id"`
	Name      string   `json:"name,omitempty"`
	Direction string   `json:"direction"`
	Action    string   `json:"action"`
	State     string   `json:"state,omitempty"`
	Protocol  string   `json:"protocol,omitempty"`
	Remote    []string `json:"remote,omitempty"`
	Ports     []string `json:"ports,omitempty"`
	Interface string   `json:"interface,omitempty"`
	Log       string   `json:"log,omitempty"`
	Note      string   `json:"note,omitempty"`
}

// Encode writes a set as rules.json: fixed field order, defaults left out, two spaces, a final
// newline. The same set always gives the same bytes and Decode gives the set back. A set that does
// not validate, or whose file would be too large to read again, is an error.
func Encode(s Set) ([]byte, error) {
	if err := Validate(s); err != nil {
		return nil, err
	}
	file := fileJSON{Version: Version, Rules: make([]ruleJSON, 0, len(s.Rules))}
	for _, r := range s.Rules {
		file.Rules = append(file.Rules, ruleJSON{
			ID:        r.ID.String(),
			Name:      r.Name.String(),
			Direction: r.Direction.String(),
			Action:    r.Action.String(),
			State:     unlessDefault(r.State),
			Protocol:  unlessDefault(r.Protocol),
			Remote:    texts(r.Remote),
			Ports:     texts(r.Ports),
			Interface: unlessDefault(r.Interface),
			Log:       unlessDefault(r.Log),
			Note:      r.Note.String(),
		})
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(file); err != nil {
		return nil, err
	}
	if out.Len() > MaxFileBytes {
		return nil, Errors{{Message: "the rules do not fit into the largest allowed file"}}
	}
	return out.Bytes(), nil
}

type stringer interface{ String() string }

func unlessDefault[T interface {
	comparable
	stringer
}](v T) string {
	var zero T
	if v == zero {
		return ""
	}
	return v.String()
}

func texts[T stringer](list []T) []string {
	out := make([]string, len(list))
	for i, entry := range list {
		out[i] = entry.String()
	}
	return out
}
