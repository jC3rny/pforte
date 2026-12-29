// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package launchd is the only place that runs launchctl.
package launchd

import (
	"context"
	"time"

	"github.com/jC3rny/pforte/internal/helper/command"
)

// Path of the real launchctl.
const Path = "/bin/launchctl"

const (
	domain   = "system"
	attempts = 5
	pause    = 500 * time.Millisecond
)

// Client runs one launchctl.
type Client struct{ tool command.Tool }

// New returns a client for the launchctl at path.
func New(path string, timeout time.Duration) Client {
	return Client{command.Tool{Path: path, Timeout: timeout}}
}

// Registered reports whether launchd knows the daemon.
func (c Client) Registered(ctx context.Context, label string) bool {
	_, err := c.tool.Run(ctx, nil, "print", domain+"/"+label)
	return err == nil
}

// Register makes launchd read the plist, which also starts a daemon with RunAtLoad. launchctl may
// refuse for a moment after the daemon was removed, so it is tried several times.
func (c Client) Register(ctx context.Context, plist string) error {
	for attempt := 1; ; attempt++ {
		_, err := c.tool.Run(ctx, nil, "bootstrap", domain, plist)
		if err == nil || attempt == attempts {
			return err
		}
		time.Sleep(pause)
	}
}

// Remove makes launchd forget the daemon. One that it does not know is fine.
func (c Client) Remove(ctx context.Context, label string) error {
	if !c.Registered(ctx, label) {
		return nil
	}
	_, err := c.tool.Run(ctx, nil, "bootout", domain+"/"+label)
	if err != nil && !c.Registered(ctx, label) {
		return nil
	}
	return err
}
