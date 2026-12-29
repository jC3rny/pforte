// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Dir is a directory whose files only its owner changes.
type Dir struct {
	path  string
	owner uint32
}

// NewDir names a directory. It is checked when it is used.
func NewDir(path string, owner uint32) Dir { return Dir{path, owner} }

// Path returns the path of a file in the directory.
func (d Dir) Path(name string) string { return filepath.Join(d.path, name) }

// Create makes the directory with exactly mode if it is missing.
func (d Dir) Create(mode fs.FileMode) error {
	if err := os.Mkdir(d.path, mode); errors.Is(err, fs.ErrExist) {
		return d.check()
	} else if err != nil {
		return plain(d.path, err)
	}
	if err := os.Chmod(d.path, mode); err != nil { // the umask may have taken bits away
		return plain(d.path, err)
	}
	return d.check()
}

func (d Dir) check() error {
	info, err := os.Lstat(d.path)
	if err != nil {
		return plain(d.path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a directory", d.path)
	}
	return checkOne(d.path, d.owner)
}

// Read reads a file that only the owner can change. A missing file is fs.ErrNotExist.
func (d Dir) Read(name string, limit int64) ([]byte, error) {
	if err := d.check(); err != nil {
		return nil, err
	}
	data, info, err := read(d.Path(name), []uint32{d.owner}, limit)
	if err == nil && info.Mode().Perm()&writableByOthers != 0 {
		return nil, fmt.Errorf("%q is writable by others", d.Path(name))
	}
	return data, err
}

// ID identifies the file itself, not its content: replacing the file always gives another ID. It is 0
// when the file is missing.
func (d Dir) ID(name string) (uint64, error) {
	info, err := os.Lstat(d.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, plain(d.Path(name), err)
	}
	return info.Sys().(*syscall.Stat_t).Ino, nil
}

// Write replaces a file in one step.
func (d Dir) Write(name string, data []byte, mode fs.FileMode) error {
	staged, err := d.Stage(name, data, mode)
	if err != nil {
		return err
	}
	return staged.Commit()
}

// Remove deletes a file. A missing one is fine.
func (d Dir) Remove(name string) error {
	if err := os.Remove(d.Path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return plain(d.Path(name), err)
	}
	return nil
}

// Purge deletes the named files and the unfinished ones that a killed process left for them.
func (d Dir) Purge(names []string) error {
	entries, err := os.ReadDir(d.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return plain(d.path, err)
	}
	var errs []error
	for _, entry := range entries {
		base, _, _ := strings.Cut(entry.Name(), tempMark)
		if slices.Contains(names, base) {
			errs = append(errs, d.Remove(entry.Name()))
		}
	}
	return errors.Join(errs...)
}

// tempMark comes between the name of a file and the process that is writing it.
const tempMark = ".tmp."

// Staged is a file that is written completely but not in its place yet.
type Staged struct {
	dir  Dir
	name string
	temp string
}

// Stage writes the new content next to the file, down to the disk. Everything that is likely to fail
// fails here, before Commit.
func (d Dir) Stage(name string, data []byte, mode fs.FileMode) (staged *Staged, err error) {
	if err := d.check(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.path)
	if err != nil {
		return nil, plain(d.path, err)
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	temp := fmt.Sprintf("%s%s%d", name, tempMark, os.Getpid())
	// A leftover of a killed process with the same number. O_EXCL below refuses anything else.
	if err := root.Remove(temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, plain(d.Path(temp), err)
	}
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, plain(d.Path(temp), err)
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, errors.Join(plain(d.Path(temp), err), root.Remove(temp))
	}
	return &Staged{d, name, temp}, nil
}

// Commit puts the file in its place.
func (s *Staged) Commit() error {
	if err := os.Rename(s.dir.Path(s.temp), s.dir.Path(s.name)); err != nil {
		return errors.Join(fmt.Errorf("replace %q: %w", s.dir.Path(s.name), errors.Unwrap(err)), s.Discard())
	}
	// The rename has happened. A failure to write the directory to the disk now could only bring the
	// old file back after a power loss, so it is not reported as a failed commit.
	if root, err := os.OpenRoot(s.dir.path); err == nil {
		if dir, err := root.Open("."); err == nil {
			_ = dir.Sync()
			_ = dir.Close()
		}
		_ = root.Close()
	}
	return nil
}

// Discard removes the staged content. After Commit it does nothing.
func (s *Staged) Discard() error { return s.dir.Remove(s.temp) }
