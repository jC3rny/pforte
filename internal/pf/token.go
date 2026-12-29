// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package pf

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Token stands for one reference that keeps pf enabled. macOS disables pf with the last one.
type Token uint64

func (t Token) String() string { return strconv.FormatUint(uint64(t), 10) }

// ParseToken reads what [Token.String] wrote.
func ParseToken(s string) (Token, error) {
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, errors.New("not a pf token")
	}
	return Token(n), nil
}

// Enable enables pf and takes a reference.
func (c *Client) Enable(ctx context.Context) (Token, error) {
	out, err := c.run(ctx, nil, "-E")
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(out.Stdout + "\n" + out.Stderr) {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), "Token : "); ok {
			return ParseToken(text)
		}
	}
	return 0, errors.New("pfctl enabled pf but printed no token")
}

// Release gives a reference back. A token that pf does not know (any more) is not a failure: what
// counts is that the reference is gone afterwards.
func (c *Client) Release(ctx context.Context, token Token) error {
	_, releaseErr := c.run(ctx, nil, "-X", token.String())
	held, err := c.Holds(ctx, token)
	switch {
	case err != nil:
		return errors.Join(releaseErr, err)
	case held:
		return errors.Join(releaseErr, errors.New("pf still holds the reference of pforte"))
	}
	return nil
}

// Holds reports whether pf still counts the reference. It does not after someone used pfctl -d.
func (c *Client) Holds(ctx context.Context, token Token) (bool, error) {
	out, err := c.run(ctx, nil, "-s", "References")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out.Stdout) {
		if slices.Contains(strings.Fields(line), token.String()) {
			return true, nil
		}
	}
	return false, nil
}
