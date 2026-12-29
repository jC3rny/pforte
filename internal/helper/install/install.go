// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package install puts the root parts of pforte in place and removes them again: the helper, the
// directory of the confirmed rules and the LaunchDaemon. The program pforte itself is not installed.
package install

import (
	"bufio"
	"bytes"
	"context"
	_ "embed" // for the plist
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jC3rny/pforte/internal/helper/files"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/runstate"
)

//go:embed io.github.jc3rny.pforte.plist
var plist []byte

const (
	maxProgramBytes = 128 << 20
	maxPlistBytes   = 64 << 10
	answerYes       = "yes"
)

// Consent says whether the user is asked first.
type Consent uint8

const (
	Ask Consent = iota
	Given
)

// ErrDeclined means that the user did not agree. Nothing was changed.
var ErrDeclined = errors.New("not confirmed, nothing was changed")

// Install copies this program and registers the daemon. Running it again upgrades: files that are
// already right are not touched, and loaded rules do not change.
func Install(ctx context.Context, h *host.Host, consent Consent, in io.Reader, out io.Writer) error {
	program, err := ownProgram(h)
	if err != nil {
		return err
	}
	if err := checkPlaces(h); err != nil {
		return err
	}
	list(out, "This will create or replace:", []string{
		h.Paths.Helper + "  (this program)",
		h.Paths.Config + "/  (confirmed rules, existing ones are kept)",
		h.Paths.Plist + "  (LaunchDaemon that loads the confirmed rules at startup)",
		h.Paths.Runtime + "/  (state until the next restart)",
		h.Paths.Log + "  (output of the LaunchDaemon, written by launchd)",
	})
	if err := ask(consent, in, out); err != nil {
		return err
	}
	replaced, err := write(h, program)
	if err != nil {
		return err
	}
	// Without the lock, because launchd starts the daemon at once and that needs it.
	registered := h.Launchctl.Registered(ctx, host.Label)
	if registered && replaced {
		if err := h.Launchctl.Remove(ctx, host.Label); err != nil {
			return err
		}
	}
	if !registered || replaced {
		if err := h.Launchctl.Register(ctx, h.Paths.Plist); err != nil {
			return fmt.Errorf("the files are in place, but the LaunchDaemon could not be registered: %w", err)
		}
	}
	_, err = fmt.Fprintf(out, "Installed. The rules are managed with: sudo %s help\n", h.Paths.Helper)
	return err
}

// write reports whether the plist is a new one.
func write(h *host.Host, program []byte) (bool, error) {
	state, err := runstate.Lock(h) // not while an apply runs
	if err != nil {
		return false, err
	}
	defer func() { _ = state.Close() }()
	if err := makeParents(filepath.Dir(h.Paths.Helper), h.Owner); err != nil {
		return false, err
	}
	if err := h.Config().Create(0o755); err != nil {
		return false, err
	}
	if _, err := replace(h, h.Paths.Helper, program, maxProgramBytes, 0o755); err != nil {
		return false, err
	}
	return replace(h, h.Paths.Plist, plist, maxPlistBytes, 0o644)
}

func replace(h *host.Host, path string, data []byte, limit int64, mode fs.FileMode) (bool, error) {
	dir, name := files.NewDir(filepath.Dir(path), h.Owner), filepath.Base(path)
	if have, err := dir.Read(name, limit); err == nil && bytes.Equal(have, data) {
		if info, err := os.Lstat(path); err == nil && info.Mode().Perm() == mode {
			return false, nil
		}
	}
	return true, dir.Write(name, data, mode)
}

// ownProgram reads this program. It may still belong to the user who downloaded or built it: with
// sudo that user has already decided to run it as root.
func ownProgram(h *host.Host) ([]byte, error) {
	path, err := filepath.EvalSymlinks(h.Self[0])
	if err != nil {
		return nil, fmt.Errorf("cannot find this program: %w", err)
	}
	data, err := files.Read(path, append([]uint32{h.Owner}, h.Caller...), maxProgramBytes)
	if err != nil {
		return nil, fmt.Errorf("cannot read this program: %w", err)
	}
	return data, nil
}

// checkPlaces refuses directories that others can change: they could exchange the program that root
// runs at every start.
func checkPlaces(h *host.Host) error {
	for _, path := range []string{filepath.Dir(h.Paths.Helper), h.Paths.Config, filepath.Dir(h.Paths.Plist)} {
		for !exists(path) && path != filepath.Dir(path) {
			path = filepath.Dir(path)
		}
		if real, err := filepath.EvalSymlinks(path); err == nil && path != h.Paths.Config {
			path = real // /etc is a link on macOS
		}
		top, err := filepath.EvalSymlinks(h.Paths.Top)
		if err != nil {
			return err
		}
		if err := files.CheckOwned(top, path, h.Owner); err != nil {
			return fmt.Errorf("not a safe place for a program of root, nothing was changed\n%w", err)
		}
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func makeParents(path string, owner uint32) error {
	if exists(path) {
		return nil
	}
	if err := makeParents(filepath.Dir(path), owner); err != nil {
		return err
	}
	return files.NewDir(path, owner).Create(0o755)
}

func list(out io.Writer, title string, lines []string) {
	_, _ = fmt.Fprintf(out, "%s\n  %s\n", title, strings.Join(lines, "\n  "))
}

func ask(consent Consent, in io.Reader, out io.Writer) error {
	if consent == Given {
		return nil
	}
	if _, err := fmt.Fprint(out, `Type "yes" to continue: `); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(in, 1024)).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != answerYes {
		return ErrDeclined
	}
	return nil
}
