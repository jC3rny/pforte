// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jC3rny/pforte/internal/helper/files"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/off"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/helper/store"
)

// Uninstall takes the rules out of pf and removes what Install and the other commands wrote. The rules
// come first: if pf refuses, everything stays, so that it can be tried again.
func Uninstall(ctx context.Context, h *host.Host, consent Consent, in io.Reader, out io.Writer) error {
	list(out, "This will take the rules of pforte out of pf and remove:", []string{
		h.Paths.Plist, h.Paths.Config + "/  (confirmed rules)", h.Paths.Runtime + "/", h.Paths.Log, h.Paths.Helper,
	})
	if err := ask(consent, in, out); err != nil {
		return err
	}
	state, err := runstate.Lock(h)
	if err != nil {
		return err
	}
	defer func() { _ = state.Close() }()
	client := h.PF.Inheriting(state.LockFile())
	if err := off.Empty(ctx, client, state); err != nil {
		return fmt.Errorf("nothing was removed: %w", err)
	}
	if err := h.Launchctl.Remove(ctx, host.Label); err != nil {
		return fmt.Errorf("the rules are out of pf, but the LaunchDaemon could not be removed: %w", err)
	}
	file := func(path string) error {
		return files.NewDir(filepath.Dir(path), h.Owner).Remove(filepath.Base(path))
	}
	err = errors.Join(
		file(h.Paths.Plist),
		file(h.Paths.Log),
		directory(h.Config(), h.Paths.Config, store.Files(), out),
		directory(h.Runtime(), h.Paths.Runtime, runstate.Files(), out),
		file(h.Paths.Helper),
	)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Removed. Your draft is kept, normally ~/.config/pforte/rules.json, and so is the program pforte.")
	return err
}

// directory removes the files of pforte and then the directory. What someone else put there stays.
func directory(dir files.Dir, path string, names []string, out io.Writer) error {
	if err := dir.Purge(names); err != nil {
		return err
	}
	err := os.Remove(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.Is(err, syscall.ENOTEMPTY):
		_, _ = fmt.Fprintf(out, "Note: %s is kept, it has files that are not from pforte.\n", path)
		return nil
	}
	return err
}
