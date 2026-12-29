// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"context"
	"io"
	"strings"

	"github.com/jC3rny/pforte/internal/helper/apply"
	"github.com/jC3rny/pforte/internal/helper/boot"
	"github.com/jC3rny/pforte/internal/helper/check"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/install"
	"github.com/jC3rny/pforte/internal/helper/off"
	"github.com/jC3rny/pforte/internal/helper/refresh"
	"github.com/jC3rny/pforte/internal/helper/status"
	"github.com/jC3rny/pforte/internal/notice"
)

// needs is what must hold before a command runs.
type needs uint8

const (
	nothing needs = iota
	root          // only the right user
	safe          // also a program and rules that nobody else can change
)

// command is one subcommand. A new one is an entry in commands plus a package in internal/helper.
type command struct {
	name    string
	args    []string // names of the required arguments, shown in the help
	flags   []flag
	summary string
	needs   needs
	hidden  bool // not in the help
	run     func(ctx context.Context, h *host.Host, call call, std streams) error
}

type flag struct {
	name  string // with the dashes
	value string // name of the value, shown in the help; empty for a flag without one
}

// call is what the user typed.
type call struct {
	args  []string
	flags map[string]string // a flag without a value maps to the empty string
}

func (c call) has(name string) bool {
	_, ok := c.flags[name]
	return ok
}

const (
	flagSHA256  = "--sha256"
	flagJSON    = "--json"
	flagYes     = "--yes"
	flagStartup = "--startup"
)

var commands = []command{
	{name: "check", args: []string{"<draft>"}, summary: "validate a draft and print its pf rules (no root needed)",
		run: func(ctx context.Context, h *host.Host, call call, std streams) error {
			return check.Run(ctx, h.Resolver, call.args[0], std.out, std.err)
		}},
	{name: "apply", args: []string{"<draft>"}, flags: []flag{{flagSHA256, "<hex>"}, {flagJSON, ""}}, needs: safe,
		summary: "load a draft, keep it only if you confirm it within 30 seconds (--json: for programs)",
		run: func(ctx context.Context, h *host.Host, call call, std streams) error {
			request := apply.Request{Draft: call.args[0], SHA256: call.flags[flagSHA256], In: std.in, Out: std.out}
			if call.has(flagJSON) {
				request.Format = apply.JSON
			}
			return apply.Run(ctx, h, request)
		}},
	{name: "status", flags: []flag{{flagJSON, ""}}, needs: safe,
		summary: "show the state of pf, the loaded rules with counters, addresses and other anchors",
		run: func(ctx context.Context, h *host.Host, call call, std streams) error {
			format := status.Text
			if call.has(flagJSON) {
				format = status.JSON
			}
			return status.Run(ctx, h, format, std.out)
		}},
	{name: "refresh", needs: safe, summary: "resolve the host names of the confirmed rules again",
		run: func(ctx context.Context, h *host.Host, _ call, std streams) error {
			return refresh.Run(ctx, h, std.out)
		}},
	{name: "boot", flags: []flag{{flagStartup, ""}}, needs: safe,
		summary: "load the confirmed rules (--startup: only if nothing was loaded since the restart)",
		run: func(ctx context.Context, h *host.Host, call call, std streams) error {
			occasion := boot.Requested
			if call.has(flagStartup) {
				occasion = boot.Startup
			}
			return boot.Run(ctx, h, occasion, std.out)
		}},
	{name: "off", needs: safe, summary: "take the rules out of pf until the next restart",
		run: func(ctx context.Context, h *host.Host, _ call, std streams) error {
			return off.Run(ctx, h, std.out)
		}},
	{name: "install", flags: []flag{{flagYes, ""}}, needs: root,
		summary: "install this program as the root helper, and the LaunchDaemon",
		run: func(ctx context.Context, h *host.Host, call call, std streams) error {
			return install.Install(ctx, h, consent(call), std.in, std.out)
		}},
	{name: "uninstall", flags: []flag{{flagYes, ""}}, needs: safe, summary: "remove the rules and everything that install wrote",
		run: func(ctx context.Context, h *host.Host, call call, std streams) error {
			return install.Uninstall(ctx, h, consent(call), std.in, std.out)
		}},
	{name: "version", summary: "show version, license and source",
		run: func(_ context.Context, _ *host.Host, _ call, std streams) error {
			_, err := io.WriteString(std.out, notice.Text(name))
			return err
		}},
	{name: apply.WatchdogCommand, needs: safe, hidden: true,
		run: func(ctx context.Context, h *host.Host, _ call, _ streams) error {
			return apply.Watchdog(ctx, h)
		}},
}

func consent(call call) install.Consent {
	if call.has(flagYes) {
		return install.Given
	}
	return install.Ask
}

func (c command) authorize(h *host.Host) error {
	if c.needs == nothing {
		return nil
	}
	if err := h.CheckUser(); err != nil || c.needs == root {
		return err
	}
	return h.CheckSelf()
}

// parse accepts flags before and after the arguments, each at most once. A value is the next word or
// follows an equals sign.
func (c command) parse(words []string) (call, bool) {
	parsed := call{flags: map[string]string{}}
	for i := 0; i < len(words); i++ {
		if !strings.HasPrefix(words[i], "--") {
			parsed.args = append(parsed.args, words[i])
			continue
		}
		name, value, joined := strings.Cut(words[i], "=")
		known, ok := c.flag(name)
		if !ok || parsed.has(name) || joined && known.value == "" {
			return call{}, false
		}
		if known.value != "" && !joined {
			if i++; i == len(words) {
				return call{}, false
			}
			value = words[i]
		}
		if known.value != "" && value == "" {
			return call{}, false // an empty hash must not switch the comparison off
		}
		parsed.flags[name] = value
	}
	return parsed, len(parsed.args) == len(c.args)
}

func (c command) flag(name string) (flag, bool) {
	for _, f := range c.flags {
		if f.name == name {
			return f, true
		}
	}
	return flag{}, false
}

func (c command) line() string {
	line := name + " " + c.name
	for _, arg := range c.args {
		line += " " + arg
	}
	for _, f := range c.flags {
		line += " [" + strings.TrimSpace(f.name+" "+f.value) + "]"
	}
	return line
}
