// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package report is the interface between pfortectl status --json and the programs that read it: the
// types of the JSON document and nothing else. It uses the standard library only.
//
// Fields are added without a new version; Version changes when a field changes its meaning or goes
// away. All text in Anchor, and Problems, may contain what other programs gave to pf. It is
// untrusted: control characters must be removed before it reaches a terminal.
package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"
)

// Version of the document.
const Version = 1

// Loaded says what is in the anchor of pforte.
type Loaded string

const (
	LoadedNothing   Loaded = "nothing"   // the anchor is empty
	LoadedConfirmed Loaded = "confirmed" // exactly the confirmed rules with the stored addresses
	LoadedDifferent Loaded = "different" // something else, for example rules that wait for a confirmation
	LoadedUnknown   Loaded = "unknown"   // could not be read, see Problems
)

// Status is the whole document.
type Status struct {
	Version int       `json:"version"`
	Time    time.Time `json:"time"` // when it was made; ages count from here
	PF      PF        `json:"pf"`
	Loaded  Loaded    `json:"loaded"`
	// HasConfirmed reports whether /etc/pforte holds confirmed rules.
	HasConfirmed bool `json:"has_confirmed"`
	// SwitchedOff reports whether the anchor is empty because of pfortectl off.
	SwitchedOff bool `json:"switched_off"`
	// ApplyPending is set while an apply waits for its confirmation, or after one was killed. The next
	// apply, boot or refresh rolls a killed one back, off and uninstall empty the anchor instead.
	// status and check do nothing about it. It is false when the record of the apply cannot be read: then
	// nothing rolls it back, and Problems says so.
	ApplyPending bool `json:"apply_pending"`
	// LastApply is null when there was no apply since the last restart.
	LastApply *Apply `json:"last_apply"`
	Rules     []Rule `json:"rules"`
	Hosts     []Host `json:"hosts"`
	// OtherAnchors are read-only information about other software.
	OtherAnchors []Anchor `json:"other_anchors"`
	// Problems lists what could not be read. The parts concerned are empty.
	Problems []string `json:"problems"`
}

// PF is the state of the packet filter itself.
type PF struct {
	Enabled bool `json:"enabled"`
	// HoldsReference reports whether pforte is one of those that keep pf enabled.
	HoldsReference bool `json:"holds_reference"`
	// AnchorPoint reports whether the main ruleset evaluates com.apple/*. If not, the rules of pforte
	// have no effect even when they are loaded.
	AnchorPoint bool `json:"anchor_point"`
}

// FieldsPrefix begins the line of pfortectl help that lists the fields of a rule it knows, with spaces
// between them. It refuses a draft with any other field.
const FieldsPrefix = "Fields of a rule:"

// Outcome of an apply.
type Outcome string

const (
	OutcomeConfirmed     Outcome = "confirmed"
	OutcomeRolledBack    Outcome = "rolled_back"
	OutcomeRestoreFailed Outcome = "restore_failed" // the unconfirmed rules may still be active
)

// Apply is how the last apply ended.
type Apply struct {
	Time    time.Time `json:"time"`
	Outcome Outcome   `json:"outcome"`
	Reason  string    `json:"reason,omitempty"`
}

// Rule has the counters of one loaded rule since it was loaded. Rules are in the order in which pf asks them.
type Rule struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Evaluations uint64 `json:"evaluations"`
	Packets     uint64 `json:"packets"`
	Bytes       uint64 `json:"bytes"`
	PacketsIn   uint64 `json:"packets_in"`
	BytesIn     uint64 `json:"bytes_in"`
	PacketsOut  uint64 `json:"packets_out"`
	BytesOut    uint64 `json:"bytes_out"`
}

// Host is a host name of the confirmed rules with its stored addresses.
type Host struct {
	Name       string       `json:"name"`
	Addresses  []netip.Addr `json:"addresses"`
	ResolvedAt time.Time    `json:"resolved_at"`
}

// Anchor belongs to other software. Everything in it is untrusted text.
type Anchor struct {
	Name    string   `json:"name"`
	Rules   []string `json:"rules"`
	Problem string   `json:"problem,omitempty"` // why the rules are missing or incomplete
}

// Decode reads a document and refuses one of another version.
func Decode(data []byte) (Status, error) {
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, errors.New("the output of pfortectl status is not valid")
	}
	if status.Version != Version {
		return Status{}, fmt.Errorf("pfortectl reports version %d of its status, version %d is needed: install the matching pfortectl",
			status.Version, Version)
	}
	return status, nil
}
