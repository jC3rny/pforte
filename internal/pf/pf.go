// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package pf is the only place that runs pfctl.
//
// Everything that changes rules or tables goes through [Client.inAnchor], which puts the one anchor
// of pforte in front. No function takes the name of an anchor to change, so the main ruleset and the
// anchors of others cannot be loaded or flushed from here: there is no way to say it. The options -e,
// -d and -F all are never used.
package pf

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/jC3rny/pforte/internal/helper/command"
)

const (
	// Path of the real pfctl.
	Path = "/sbin/pfctl"
	// Anchor holds the rules of pforte. macOS evaluates com.apple/* in alphabetical order.
	Anchor = "com.apple/900.pforte"
	// anchorPoint is the start of the line in the main ruleset that makes pf evaluate Anchor.
	anchorPoint = `anchor "com.apple/*"`
)

// Client runs one pfctl.
type Client struct{ tool command.Tool }

// New returns a client for the pfctl at path. Every call is killed after timeout.
func New(path string, timeout time.Duration) *Client {
	return &Client{command.Tool{Path: path, Timeout: timeout}}
}

// Inheriting returns a client whose pfctl processes hold files open for as long as they run.
func (c *Client) Inheriting(files ...*os.File) *Client {
	tool := c.tool
	tool.Inherit = files
	return &Client{tool}
}

// run judges by the exit code and by failed ioctls: several commands of pfctl report those on stderr
// and still exit with 0. Other text on stderr is normal.
func (c *Client) run(ctx context.Context, stdin []byte, args ...string) (command.Output, error) {
	out, err := c.tool.Run(ctx, stdin, args...)
	if err == nil && strings.Contains(out.Stderr, "DIOC") {
		err = fmt.Errorf("%s %s: %s", c.tool.Path, strings.Join(args, " "), command.Printable(out.Stderr))
	}
	return out, err
}

// inAnchor runs pfctl on the anchor of pforte.
func (c *Client) inAnchor(ctx context.Context, stdin []byte, args ...string) (command.Output, error) {
	return c.run(ctx, stdin, append([]string{"-a", Anchor}, args...)...)
}

// The optimizer is off because it may merge rules, and with them their labels and counters.

// Check parses a ruleset without loading it.
func (c *Client) Check(ctx context.Context, text []byte) error {
	_, err := c.inAnchor(ctx, text, "-o", "none", "-n", "-f", "-")
	return err
}

// Load replaces all rules and tables of the anchor in one step. On failure pf keeps the old ones.
func (c *Client) Load(ctx context.Context, text []byte) error {
	_, err := c.inAnchor(ctx, text, "-o", "none", "-f", "-")
	return err
}

// Flush empties the anchor and checks that it is empty. A flush of tables fails when the anchor went
// away with its last rule, so tables are flushed only when some are left.
func (c *Client) Flush(ctx context.Context) error {
	if _, err := c.inAnchor(ctx, nil, "-F", "rules"); err != nil {
		return err
	}
	live, err := c.Live(ctx)
	if err != nil || live.Empty() {
		return err
	}
	_, flushErr := c.inAnchor(ctx, nil, "-F", "Tables")
	if live, err = c.Live(ctx); err != nil {
		return errors.Join(flushErr, err)
	}
	if !live.Empty() {
		return errors.Join(flushErr, errors.New("the anchor is not empty after the flush"))
	}
	return nil
}

// ReplaceTable gives a table of the anchor a new content and leaves rules and counters alone.
func (c *Client) ReplaceTable(ctx context.Context, name string, entries []string) error {
	if !validTable(name) {
		return errors.New("not a table name")
	}
	_, err := c.inAnchor(ctx, []byte(strings.Join(entries, "\n")+"\n"), "-t", name, "-T", "replace", "-f", "-")
	return err
}

// Kill names the states between one network and the rest of the world.
type Kill struct {
	from, to netip.Prefix
}

// KillFrom selects the states that hosts in remote opened.
func KillFrom(remote netip.Prefix) (Kill, error) { return newKill(remote, true) }

// KillTo selects the states that were opened to hosts in remote.
func KillTo(remote netip.Prefix) (Kill, error) { return newKill(remote, false) }

// newKill refuses a remote that covers everything, so a kill never has a wildcard on both sides.
func newKill(remote netip.Prefix, from bool) (Kill, error) {
	if !remote.IsValid() || remote.Bits() == 0 || remote.Addr().Is4In6() {
		return Kill{}, errors.New("states are killed only for a specific remote")
	}
	if from {
		return Kill{from: remote.Masked()}, nil
	}
	everything := netip.PrefixFrom(netip.IPv6Unspecified(), 0)
	if remote.Addr().Is4() {
		everything = netip.PrefixFrom(netip.IPv4Unspecified(), 0)
	}
	return Kill{from: everything, to: remote.Masked()}, nil
}

// KillStates ends the open connections that kill selects. pf cannot limit this to a port, a protocol
// or an interface.
func (c *Client) KillStates(ctx context.Context, kill Kill) error {
	if !kill.from.IsValid() {
		return errors.New("empty state selection")
	}
	args := []string{"-k", kill.from.String()}
	if kill.to.IsValid() {
		args = append(args, "-k", kill.to.String())
	}
	_, err := c.run(ctx, nil, args...)
	return err
}
