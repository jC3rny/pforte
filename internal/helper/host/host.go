// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package host describes the machine the helper works on: paths, tools, limits and the caller.
// Everything the commands need from outside comes in here. Only Go code can build a different Host,
// which is how the tests work on a temporary directory; no flag or environment variable can.
package host

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jC3rny/pforte/internal/helper/files"
	"github.com/jC3rny/pforte/internal/helper/launchd"
	"github.com/jC3rny/pforte/internal/helper/resolve"
	"github.com/jC3rny/pforte/internal/pf"
)

// Label names the LaunchDaemon.
const Label = "io.github.jc3rny.pforte"

const toolTimeout = 10 * time.Second

// Paths are the places the helper uses.
type Paths struct {
	Top     string // the ownership checks end here
	Config  string // confirmed rules
	Runtime string // lock, token, running apply; gone after a restart
	Helper  string // where install puts pfortectl
	Plist   string // the LaunchDaemon
	Log     string // output of the LaunchDaemon
}

// Timing are the time limits of apply and boot.
type Timing struct {
	Countdown    time.Duration // for the confirmation
	Tick         time.Duration // how often the countdown is checked
	Grace        time.Duration // how long the watchdog may take beyond the countdown
	RestorePause time.Duration // between two attempts to restore
	BootWait     time.Duration // for the main ruleset of macOS
}

// Host is what the commands work with.
type Host struct {
	Paths     Paths
	Timing    Timing
	Owner     uint32   // user that owns everything trusted, and that must run the commands
	User      int      // user running the command
	Caller    []uint32 // user behind sudo, when there is one
	Self      []string // this program and the arguments that come before a command
	BootID    string   // differs after every restart
	PF        *pf.Client
	Launchctl launchd.Client
	Resolver  resolve.Resolver
	Now       func() time.Time
}

// Real returns the Host of this Mac.
func Real() (*Host, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("cannot find the own program: %w", err)
	}
	bootID, err := bootSession()
	if err != nil {
		return nil, fmt.Errorf("cannot tell restarts apart: %w", err)
	}
	h := &Host{
		Paths: Paths{
			Top:     "/",
			Config:  "/etc/pforte",
			Runtime: "/var/run/pforte",
			Helper:  "/usr/local/libexec/pfortectl",
			Plist:   "/Library/LaunchDaemons/" + Label + ".plist",
			Log:     "/var/log/pforte.log",
		},
		Timing: Timing{
			Countdown:    30 * time.Second,
			Tick:         200 * time.Millisecond,
			Grace:        3 * time.Minute,
			RestorePause: time.Second,
			BootWait:     30 * time.Second,
		},
		User:      os.Geteuid(),
		Self:      []string{self},
		BootID:    bootID,
		PF:        pf.New(pf.Path, toolTimeout),
		Launchctl: launchd.New(launchd.Path, toolTimeout),
		Resolver:  net.DefaultResolver,
		Now:       time.Now,
	}
	// sudo sets it. It only widens whose draft is accepted, and whoever is root could change the
	// owner of the file anyway.
	if uid, err := strconv.ParseUint(os.Getenv("SUDO_UID"), 10, 32); err == nil {
		h.Caller = []uint32{uint32(uid)}
	}
	return h, nil
}

// ErrNotRoot is returned for a command that needs root.
var ErrNotRoot = errors.New("this command needs root, run it with sudo")

// CheckUser checks that root runs the command.
func (h *Host) CheckUser() error {
	if h.User != int(h.Owner) {
		return ErrNotRoot
	}
	return nil
}

// CheckSelf checks that nobody but root can change this program or the confirmed rules.
func (h *Host) CheckSelf() error {
	if err := files.CheckOwned(h.Paths.Top, h.Self[0], h.Owner); err != nil {
		return fmt.Errorf("this program must not be changeable by others when it runs as root\n"+
			"%w\nInstall it with: sudo %s install, then run %s", err, filepath.Base(h.Self[0]), h.Paths.Helper)
	}
	if err := files.CheckOwned(h.Paths.Top, h.Paths.Config, h.Owner); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the confirmed rules must not be changeable by others\n%w", err)
	}
	return nil
}

// Config is the directory of the confirmed rules.
func (h *Host) Config() files.Dir { return files.NewDir(h.Paths.Config, h.Owner) }

// Runtime is the directory of the state that ends with a restart.
func (h *Host) Runtime() files.Dir { return files.NewDir(h.Paths.Runtime, h.Owner) }
