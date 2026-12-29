// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package pf

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jC3rny/pforte/internal/helper/command"
)

// Limits of what is read from anchors that belong to others.
const (
	maxAnchors     = 128
	maxAnchorRules = 2000
)

// Enabled reports whether pf filters at all.
func (c *Client) Enabled(ctx context.Context) (bool, error) {
	out, err := c.run(ctx, nil, "-s", "info")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out.Stdout) {
		if state, ok := strings.CutPrefix(line, "Status: "); ok {
			switch {
			case strings.HasPrefix(state, "Enabled"):
				return true, nil
			case strings.HasPrefix(state, "Disabled"):
				return false, nil
			}
		}
	}
	return false, errors.New("pfctl did not say whether pf is enabled")
}

// HasAnchorPoint reports whether the main ruleset evaluates the anchors below com.apple. Without it
// the rules of pforte have no effect.
func (c *Client) HasAnchorPoint(ctx context.Context) (bool, error) {
	out, err := c.run(ctx, nil, "-s", "rules")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out.Stdout) {
		if strings.HasPrefix(line, anchorPoint) {
			return true, nil
		}
	}
	return false, nil
}

// Counters of one label.
type Counters struct {
	Evaluations, Packets, Bytes, PacketsIn, BytesIn, PacketsOut, BytesOut uint64
}

// Counters returns the counters of the anchor, summed by label: pf makes several rules of one.
func (c *Client) Counters(ctx context.Context) (map[string]Counters, error) {
	out, err := c.inAnchor(ctx, nil, "-s", "labels")
	if err != nil {
		return nil, err
	}
	sums := map[string]Counters{}
	for line := range strings.Lines(out.Stdout) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 8 {
			return nil, errors.New("pfctl printed counters in an unknown form")
		}
		sum := sums[fields[0]]
		for i, counter := range []*uint64{&sum.Evaluations, &sum.Packets, &sum.Bytes,
			&sum.PacketsIn, &sum.BytesIn, &sum.PacketsOut, &sum.BytesOut} {
			n, err := strconv.ParseUint(fields[i+1], 10, 64)
			if err != nil {
				return nil, errors.New("pfctl printed counters in an unknown form")
			}
			*counter += n
		}
		sums[fields[0]] = sum
	}
	return sums, nil
}

// Other is an anchor that does not belong to pforte. Name and Rules are text from pfctl.
type Other struct {
	Name  string
	Rules []string
	Err   error // why the rules could not be read
}

// Others reads all anchors but the one of pforte.
func (c *Client) Others(ctx context.Context) ([]Other, error) {
	names, err := c.anchors(ctx)
	if err != nil {
		return nil, err
	}
	var others []Other
	for _, name := range names {
		if name == Anchor {
			continue
		}
		if len(others) == maxAnchors {
			return others, fmt.Errorf("only the first %d anchors are shown", maxAnchors)
		}
		other := Other{Name: name}
		if strings.HasSuffix(name, "*") || command.Printable(name) != name {
			other.Err = errors.New("the name of the anchor is unusual, its rules are not read")
		} else if out, err := c.run(ctx, nil, "-a", name, "-s", "rules"); err != nil {
			other.Err = err
		} else {
			for line := range strings.Lines(out.Stdout) {
				if len(other.Rules) == maxAnchorRules {
					other.Err = fmt.Errorf("only the first %d rules are shown", maxAnchorRules)
					break
				}
				other.Rules = append(other.Rules, strings.TrimRight(line, "\n"))
			}
		}
		others = append(others, other)
	}
	return others, nil
}

// anchors lists the full names of all anchors.
func (c *Client) anchors(ctx context.Context) ([]string, error) {
	out, err := c.run(ctx, nil, "-v", "-s", "Anchors")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(out.Stdout) {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}
