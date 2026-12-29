// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"errors"
	"strings"
)

// Direction is seen from this machine. It has no default, the zero value is invalid.
type Direction uint8

const (
	In Direction = iota + 1
	Out
)

// Action has no default, the zero value is invalid.
type Action uint8

const (
	Pass Action = iota + 1
	Block
)

// State says whether a rule is rendered.
type State uint8

const (
	Enabled State = iota
	Disabled
)

// Protocol is the transport protocol. ICMP stands for ICMP and ICMPv6.
type Protocol uint8

const (
	AnyProtocol Protocol = iota
	TCP
	UDP
	ICMP
)

// HasPorts reports whether a rule for this protocol may name ports.
func (p Protocol) HasPorts() bool { return p == TCP || p == UDP }

// Log says whether pf logs matching packets.
type Log uint8

const (
	LogOff Log = iota
	LogOn
)

// names pairs each value of an enum with its spelling in JSON.
type names[T comparable] []struct {
	value T
	text  string
}

var (
	directions = names[Direction]{{In, "in"}, {Out, "out"}}
	actions    = names[Action]{{Pass, "pass"}, {Block, "block"}}
	states     = names[State]{{Enabled, "enabled"}, {Disabled, "disabled"}}
	protocols  = names[Protocol]{{AnyProtocol, wordAny}, {TCP, "tcp"}, {UDP, "udp"}, {ICMP, "icmp"}}
	logs       = names[Log]{{LogOff, "off"}, {LogOn, "on"}}
)

func (n names[T]) parse(s string) (T, error) {
	var texts []string
	for _, entry := range n {
		if entry.text == s {
			return entry.value, nil
		}
		texts = append(texts, entry.text)
	}
	var zero T
	return zero, errors.New("must be one of: " + strings.Join(texts, ", "))
}

func (n names[T]) has(v T) bool {
	for _, entry := range n {
		if entry.value == v {
			return true
		}
	}
	return false
}

func (n names[T]) text(v T) string {
	for _, entry := range n {
		if entry.value == v {
			return entry.text
		}
	}
	return "invalid"
}

func (d Direction) String() string { return directions.text(d) }
func (a Action) String() string    { return actions.text(a) }
func (s State) String() string     { return states.text(s) }
func (p Protocol) String() string  { return protocols.text(p) }
func (l Log) String() string       { return logs.text(l) }

func ParseDirection(s string) (Direction, error) { return directions.parse(s) }
func ParseAction(s string) (Action, error)       { return actions.parse(s) }
func ParseState(s string) (State, error)         { return states.parse(s) }
func ParseProtocol(s string) (Protocol, error)   { return protocols.parse(s) }
func ParseLog(s string) (Log, error)             { return logs.parse(s) }
