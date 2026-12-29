// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package store keeps the confirmed rules in /etc/pforte.
//
// rules.json is the truth: replacing it is the moment a change is confirmed. addresses.json has the
// last known addresses of its host names, so that the rules load without a network. pforte.conf is
// derived from both for people, with the names of the rules as comments. The helper never reads rules
// from it and never gives it to pfctl.
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jC3rny/pforte/internal/helper/files"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/render"
	"github.com/jC3rny/pforte/internal/rules"
)

const (
	rulesFile     = "rules.json"
	addressesFile = "addresses.json"
	renderedFile  = "pforte.conf"

	addressesVersion  = 1
	maxAddressesBytes = 16 << 20
	fileMode          = 0o644 // the UI reads them without root
)

// Files names all files in the directory.
func Files() []string { return []string{rulesFile, addressesFile, renderedFile} }

// ErrNone means that no rules were ever confirmed.
var ErrNone = errors.New("there are no confirmed rules")

// Host is what is known about a host name.
type Host struct {
	Addresses  []netip.Addr `json:"addresses"`
	ResolvedAt time.Time    `json:"resolved_at"`
}

// Hosts are the known host names.
type Hosts map[string]Host

// Addresses is the form that the renderer takes.
func (h Hosts) Addresses() render.Addresses {
	addresses := render.Addresses{}
	for name, host := range h {
		addresses[name] = host.Addresses
	}
	return addresses
}

// Rules are the confirmed rules, or those about to be.
type Rules struct {
	Set   rules.Set
	JSON  []byte // rules.json
	Hosts Hosts
}

// Render returns the text for pf.
func (r Rules) Render() ([]byte, error) { return render.Ruleset(r.Set, r.Hosts.Addresses()) }

// annotated returns the text for pforte.conf.
func (r Rules) annotated() ([]byte, error) { return render.Annotated(r.Set, r.Hosts.Addresses()) }

// SameTables reports whether the loaded rules use exactly the tables that these rules need. pf keeps the
// table of a removed rule while a connection of that rule is open. No rule uses it, so it does not count.
func (r Rules) SameTables(live pf.Live) bool {
	left := map[string]pf.Table{}
	for _, table := range live.Tables {
		left[table.Name] = table
	}
	for _, rule := range r.Set.Rules {
		if rule.State != rules.Enabled || len(rule.Remote) == 0 {
			continue
		}
		name := render.TableName(rule.ID)
		entries, err := render.TableEntries(rule, r.Hosts.Addresses())
		table, ok := left[name]
		if err != nil || !ok || !table.Same(entries) {
			return false
		}
		delete(left, name)
	}
	for name := range left {
		if strings.Contains(live.Rules, "<"+name+">") {
			return false
		}
	}
	return true
}

type addressesJSON struct {
	Version int   `json:"version"`
	Hosts   Hosts `json:"hosts"`
}

// New builds Rules from a checked set. Only the hosts that the set needs are kept.
func New(set rules.Set, hosts Hosts) (Rules, error) {
	data, err := rules.Encode(set)
	if err != nil {
		return Rules{}, err
	}
	return Rules{set, data, needed(set, hosts)}, nil
}

func needed(set rules.Set, hosts Hosts) Hosts {
	kept := Hosts{}
	for _, name := range set.Hosts() {
		if host, ok := hosts[name]; ok {
			kept[name] = host
		}
	}
	return kept
}

// Read returns the confirmed rules, or ErrNone.
func Read(dir files.Dir) (Rules, error) {
	data, err := dir.Read(rulesFile, rules.MaxFileBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return Rules{}, ErrNone
	}
	if err != nil {
		return Rules{}, err
	}
	set, err := rules.Decode(data)
	if err != nil {
		return Rules{}, fmt.Errorf("%q is damaged:\n%w", dir.Path(rulesFile), err)
	}
	confirmed := Rules{Set: set, JSON: data, Hosts: Hosts{}}
	data, err = dir.Read(addressesFile, maxAddressesBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return confirmed, nil // enough for rules without host names; rendering reports the others
	}
	if err != nil {
		return Rules{}, err
	}
	var stored addressesJSON
	if err := json.Unmarshal(data, &stored); err != nil || stored.Version != addressesVersion {
		return Rules{}, fmt.Errorf("%q is damaged", dir.Path(addressesFile))
	}
	confirmed.Hosts = needed(set, stored.Hosts)
	return confirmed, nil
}

// Commit makes next the confirmed rules. On an error the old rules are still the confirmed ones.
// The addresses are replaced first and still contain those of the old rules, so that an interruption
// at any point leaves rules that can be loaded. rules.json is replaced last.
func Commit(dir files.Dir, old Hosts, next Rules) error {
	merged := Hosts{}
	for name, host := range old {
		merged[name] = host
	}
	for name, host := range next.Hosts {
		merged[name] = host
	}
	return write(dir, Rules{next.Set, next.JSON, merged}, true)
}

// UpdateHosts stores new addresses for the confirmed rules.
func UpdateHosts(dir files.Dir, confirmed Rules) error { return write(dir, confirmed, false) }

// write stages everything before it replaces anything. When a replacement fails nevertheless, the files
// before it get their old content back.
func write(dir files.Dir, next Rules, withRules bool) (err error) {
	rendered, err := next.annotated()
	if err != nil {
		return err
	}
	addresses, err := json.MarshalIndent(addressesJSON{addressesVersion, next.Hosts}, "", "  ")
	if err != nil {
		return err
	}
	contents := map[string][]byte{addressesFile: append(addresses, '\n'), renderedFile: rendered}
	order := []string{addressesFile, renderedFile}
	if withRules {
		contents[rulesFile] = next.JSON
		order = append(order, rulesFile)
	}
	var staged []*files.Staged
	defer func() {
		for _, file := range staged {
			err = errors.Join(err, file.Discard())
		}
	}()
	var undo []func() error
	for _, name := range order {
		undo = append(undo, restoring(dir, name))
		file, err := dir.Stage(name, contents[name], fileMode)
		if err != nil {
			return err
		}
		staged = append(staged, file)
	}
	for i, file := range slices.Clone(staged) {
		if err := file.Commit(); err != nil {
			for _, step := range slices.Backward(undo[:i]) {
				err = errors.Join(err, step())
			}
			return err
		}
		staged = staged[1:]
	}
	return nil
}

// restoring remembers a file as it is now and returns what brings it back. A file that cannot be read
// is worth nothing and stays replaced.
func restoring(dir files.Dir, name string) func() error {
	old, err := dir.Read(name, maxAddressesBytes)
	switch {
	case err == nil:
		return func() error { return dir.Write(name, old, fileMode) }
	case errors.Is(err, fs.ErrNotExist):
		return func() error { return dir.Remove(name) }
	default:
		return func() error { return nil }
	}
}

// Repair writes pforte.conf again when it is not what the confirmed rules render to. That happens
// when a commit was interrupted between its last two steps.
func Repair(dir files.Dir, confirmed Rules) error {
	rendered, err := confirmed.annotated()
	if err != nil {
		return err
	}
	if have, err := dir.Read(renderedFile, maxAddressesBytes); err == nil && bytes.Equal(have, rendered) {
		return nil
	}
	return dir.Write(renderedFile, rendered, fileMode)
}

// ID changes whenever rules.json is replaced, also by the same content.
func ID(dir files.Dir) (uint64, error) { return dir.ID(rulesFile) }
