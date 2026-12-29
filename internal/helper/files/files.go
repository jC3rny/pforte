// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package files reads and writes files that root trusts: it checks who can change them, never follows
// a link in place of a file and replaces files in one step.
package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const writableByOthers = 0o022

// CheckOwned checks that only owner can change path: path itself and every directory above it, up to
// and including top, belong to owner and are not writable by group or others. path must not be a
// link. A link in a directory above it is followed when it belongs to owner, as /etc does on macOS.
func CheckOwned(top, path string, owner uint32) error {
	info, err := os.Lstat(path)
	if err != nil {
		return plain(path, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%q is a symbolic link", path)
	}
	for at := path; ; at = filepath.Dir(at) {
		if err := checkOne(at, owner); err != nil {
			return err
		}
		if at == top || at == filepath.Dir(at) {
			break
		}
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return plain(path, err)
	}
	if real != path {
		realTop, err := filepath.EvalSymlinks(top)
		if err != nil {
			return plain(top, err)
		}
		return CheckOwned(realTop, real, owner)
	}
	return nil
}

func checkOne(path string, owner uint32) error {
	info, err := os.Lstat(path)
	if err != nil {
		return plain(path, err)
	}
	if uid := ownerOf(info); uid != owner {
		return fmt.Errorf("%q belongs to user %d, it must belong to user %d: sudo chown %d %s",
			path, uid, owner, owner, quoteShell(path))
	}
	// The mode of a link means nothing.
	if info.Mode()&fs.ModeSymlink == 0 && info.Mode().Perm()&writableByOthers != 0 {
		return fmt.Errorf("%q is writable by others: sudo chmod go-w %s", path, quoteShell(path))
	}
	return nil
}

func quoteShell(path string) string { return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'" }

func ownerOf(info fs.FileInfo) uint32 { return info.Sys().(*syscall.Stat_t).Uid }

// plain quotes the path of an error, it may hold control characters.
func plain(path string, err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return fmt.Errorf("%q: %w", path, err)
}

// Read reads a regular file that belongs to one of owners. A link in place of the file is refused.
// A file longer than limit is an error.
func Read(path string, owners []uint32, limit int64) ([]byte, error) {
	data, _, err := read(path, owners, limit)
	return data, err
}

func read(path string, owners []uint32, limit int64) (data []byte, info fs.FileInfo, err error) {
	// O_NONBLOCK: opening a named pipe must not wait for a writer.
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, nil, fmt.Errorf("%q is a symbolic link", path)
	}
	if err != nil {
		return nil, nil, plain(path, err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { err = errors.Join(err, file.Close()) }()
	// Checked on the open file, so that nothing can be exchanged between the check and the read.
	info, err = file.Stat()
	switch {
	case err != nil:
		return nil, nil, plain(path, err)
	case !info.Mode().IsRegular():
		return nil, nil, fmt.Errorf("%q is not a regular file", path)
	case !slices.Contains(owners, ownerOf(info)):
		return nil, nil, fmt.Errorf("%q belongs to user %d, that is not allowed", path, ownerOf(info))
	}
	data, err = io.ReadAll(io.LimitReader(file, limit+1))
	switch {
	case err != nil:
		return nil, nil, plain(path, err)
	case int64(len(data)) > limit:
		return nil, nil, fmt.Errorf("%q is too large, at most %d bytes are allowed", path, limit)
	}
	return data, info, nil
}
