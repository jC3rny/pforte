// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package check validates a draft and shows the pf rules it renders to, with the names as comments. It needs no root, changes
// nothing and does not talk to pf.
package check

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jC3rny/pforte/internal/helper/resolve"
	"github.com/jC3rny/pforte/internal/render"
	"github.com/jC3rny/pforte/internal/rules"
)

// Run reads the draft at path, resolves its host names and writes the rendered rules to out and
// warnings to notes. Nothing is written when anything is wrong.
func Run(ctx context.Context, resolver resolve.Resolver, path string, out, notes io.Writer) error {
	data, err := readDraft(path)
	if err != nil {
		return err
	}
	set, err := rules.Decode(data)
	if err != nil {
		return fmt.Errorf("the draft is not valid:\n%w", err)
	}
	hosts := set.Hosts()
	addresses, failed := resolve.Hosts(ctx, resolver, hosts)
	var errs []error
	for _, host := range hosts {
		if err := failed[host]; err != nil {
			errs = append(errs, fmt.Errorf("host %s does not resolve: %q", host, err.Error()))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	text, err := render.Annotated(set, addresses)
	if err != nil {
		return err
	}
	for _, warning := range rules.Warnings(set) {
		if _, err := fmt.Fprintf(notes, "Warning: %s\n", warning); err != nil {
			return err
		}
	}
	_, err = out.Write(text)
	return err
}

func readDraft(path string) (data []byte, err error) {
	target, err := filepath.EvalSymlinks(path) // the draft may be linked from a dotfiles directory
	if err != nil {
		return nil, readError(path, err)
	}
	dir, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return nil, readError(path, err)
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	// The type is checked before opening, because opening a named pipe would wait for a writer.
	info, err := dir.Stat(filepath.Base(target))
	if err != nil {
		return nil, readError(path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", path)
	}
	file, err := dir.Open(filepath.Base(target))
	if err != nil {
		return nil, readError(path, err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	// One byte more than allowed, so that Decode sees that the file is too large.
	data, err = io.ReadAll(io.LimitReader(file, rules.MaxFileBytes+1))
	if err != nil {
		return nil, readError(path, err)
	}
	return data, nil
}

// readError quotes the path: it may hold control characters.
func readError(path string, err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return fmt.Errorf("cannot read %q: %w", path, err)
}
