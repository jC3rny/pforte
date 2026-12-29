// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	wordAny = "any" // every remote, protocol or interface
	wordAll = "all" // every port, in a form; JSON leaves the field out
)

const (
	lowerLetters = "abcdefghijklmnopqrstuvwxyz"
	digits       = "0123456789"
)

func containsOnly(s, allowed string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !strings.ContainsRune(allowed, r) })
}

// The errors of the Parse functions never repeat the input: pfortectl prints them as root.

// ParseID checks a rule id.
func ParseID(s string) (ID, error) {
	switch {
	case s == "":
		return ID{}, errors.New("must not be empty")
	case len(s) > MaxIDLength:
		return ID{}, fmt.Errorf("must have at most %d characters", MaxIDLength)
	case s[0] == '-' || !containsOnly(s, lowerLetters+digits+"-"):
		return ID{}, errors.New("must consist of a-z, 0-9 and -, and not start with -")
	}
	return ID{s}, nil
}

// ParseName checks the name of a rule. It stands in the window where the user approves the rules, so
// nothing in it may be invisible or change how the text around it is read. Empty means no name.
func ParseName(s string) (Name, error) {
	first, _ := utf8.DecodeRuneInString(s)
	switch {
	case utf8.RuneCountInString(s) > MaxNameLength:
		return Name{}, fmt.Errorf("must have at most %d characters", MaxNameLength)
	case strings.ContainsFunc(s, invisible):
		return Name{}, errors.New("must consist of visible characters on one line")
	case strings.TrimSpace(s) != s:
		return Name{}, errors.New("must not start or end with a space")
	case unicode.IsMark(first):
		return Name{}, errors.New("must not start with a combining character")
	}
	return Name{s}, nil
}

// invisible reports what must not be in a name. Some letters and marks count as printable but have no
// shape of their own, such as the Hangul fillers and the variation selectors.
func invisible(r rune) bool {
	const blankBraille = '\u2800'
	return r == utf8.RuneError || r == blankBraille || !unicode.IsPrint(r) ||
		unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// ParseInterface checks an interface name such as en0. "any" gives the zero value.
func ParseInterface(s string) (Interface, error) {
	switch {
	case s == wordAny:
		return Interface{}, nil
	case s == "":
		return Interface{}, errors.New(`must not be empty, use "any" for every interface`)
	case len(s) > maxIfaceLength:
		return Interface{}, fmt.Errorf("must have at most %d characters", maxIfaceLength)
	// Interface names end with a unit number. Asking for it keeps pf keywords out, except inet6.
	case !containsOnly(s, lowerLetters+digits), !strings.Contains(lowerLetters, s[:1]),
		!strings.Contains(digits, s[len(s)-1:]), s == "inet6":
		return Interface{}, errors.New(`must be an interface name such as en0, or "any"`)
	}
	return Interface{s}, nil
}

// ParseNote checks a note. Only printable characters are allowed: no line breaks, control characters
// or invisible characters that change the direction of text.
func ParseNote(s string) (Note, error) {
	if utf8.RuneCountInString(s) > MaxNoteLength {
		return Note{}, fmt.Errorf("must have at most %d characters", MaxNoteLength)
	}
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return Note{}, errors.New("must consist of printable characters on one line")
		}
	}
	return Note{s}, nil
}

// ParseTarget checks one entry of a remote list.
func ParseTarget(s string) (Target, error) {
	switch {
	case s == "":
		return Target{}, errors.New("must not be empty")
	case s == wordAny:
		return Target{}, errors.New(`"any" stands alone, not in a list`)
	case strings.Contains(s, "%"):
		return Target{}, errors.New("must not have an IPv6 zone, use the interface field")
	case strings.Contains(s, "/"):
		return parseNetwork(s)
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		if addr.Is4In6() {
			return Target{}, errMapped
		}
		return Target{prefix: netip.PrefixFrom(addr, addr.BitLen())}, nil
	}
	if strings.Contains(s, ":") {
		return Target{}, errors.New("not a valid IPv6 address")
	}
	return parseHost(s)
}

var errMapped = errors.New("must not be an IPv4-mapped IPv6 address, write the IPv4 address")

func parseNetwork(s string) (Target, error) {
	prefix, err := netip.ParsePrefix(s)
	switch {
	case err != nil:
		return Target{}, errors.New("not a valid network, expected address/bits")
	case prefix.Addr().Is4In6():
		return Target{}, errMapped
	case prefix.Bits() == 0:
		return Target{}, errors.New(`covers every address, use "any" as the remote`)
	case prefix != prefix.Masked():
		// Printed from the parsed value, so nothing of the raw input is repeated.
		return Target{}, fmt.Errorf("has host bits set, the network is %s", prefix.Masked())
	}
	return Target{prefix: prefix}, nil
}

func parseHost(s string) (Target, error) {
	host := strings.ToLower(s)
	if len(host) > 253 {
		return Target{}, errors.New("host name must have at most 253 characters")
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		switch {
		case label == "" || len(label) > 63:
			return Target{}, errors.New("each part of a host name must have 1 to 63 characters")
		case !containsOnly(label, lowerLetters+digits+"-"), label[0] == '-', label[len(label)-1] == '-':
			return Target{}, errors.New("not an address, a network or a host name")
		}
	}
	// A resolver reads 192.0.2.300 or 0x7f.1 as a number, not as a name. No top-level domain is numeric.
	last := labels[len(labels)-1]
	hex, isHex := strings.CutPrefix(last, "0x")
	if containsOnly(last, digits) || isHex && containsOnly(hex, digits+"abcdef") {
		return Target{}, errors.New("not a valid IPv4 address")
	}
	return Target{host: host}, nil
}

// ParsePortRange checks one entry of a port list, "443" or "8000-8010".
func ParsePortRange(s string) (PortRange, error) {
	low, high, isRange := strings.Cut(s, "-")
	first, err := parsePort(low)
	if err != nil {
		return PortRange{}, err
	}
	if !isRange {
		return PortRange{first, first}, nil
	}
	last, err := parsePort(high)
	if err != nil {
		return PortRange{}, err
	}
	if first > last {
		return PortRange{}, errors.New("a range must start with the lower port")
	}
	return PortRange{first, last}, nil
}

func parsePort(s string) (uint16, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 || s[0] == '0' {
		return 0, errors.New("must be a port from 1 to 65535 or a range such as 8000-8010")
	}
	return uint16(n), nil
}

func (p PortRange) String() string {
	first := strconv.Itoa(int(p.first))
	if p.first == p.last {
		return first
	}
	return first + "-" + strconv.Itoa(int(p.last))
}

// ParseRemote reads the remote field of a form: "any", or entries separated by commas or spaces.
// Empty text is an error, so that a forgotten field does not open or block everything.
func ParseRemote(s string) ([]Target, error) {
	return parseList(s, wordAny, MaxRemotes, ParseTarget)
}

// ParsePorts reads the ports field of a form: "all", or entries separated by commas or spaces.
func ParsePorts(s string) ([]PortRange, error) {
	return parseList(s, wordAll, MaxPorts, ParsePortRange)
}

// FormatRemote is the inverse of ParseRemote.
func FormatRemote(remote []Target) string { return formatList(remote, wordAny) }

// FormatPorts is the inverse of ParsePorts.
func FormatPorts(ports []PortRange) string { return formatList(ports, wordAll) }

func parseList[T any](s, everything string, limit int, parse func(string) (T, error)) ([]T, error) {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	switch {
	case len(parts) == 0:
		return nil, fmt.Errorf("must not be empty, use %q", everything)
	case len(parts) == 1 && parts[0] == everything:
		return nil, nil
	case len(parts) > limit:
		return nil, fmt.Errorf("must have at most %d entries", limit)
	}
	list := make([]T, 0, len(parts))
	for i, part := range parts {
		entry, err := parse(part)
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", i+1, err)
		}
		list = append(list, entry)
	}
	return list, nil
}

func formatList[T fmt.Stringer](list []T, everything string) string {
	if len(list) == 0 {
		return everything
	}
	texts := make([]string, len(list))
	for i, entry := range list {
		texts[i] = entry.String()
	}
	return strings.Join(texts, ", ")
}
