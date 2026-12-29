// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package draft reads and writes the rules file that the user edits.
//
// Decisions:
//   - The UI saves after every accepted change, so the screen and the file always agree.
//   - A file that cannot be read or is not valid is never overwritten. Replace keeps it as a backup.
//   - Save refuses when the file is not what was last read or written: another program changed it.
//     Between that comparison and the rename there is a moment in which a change could be missed.
//   - A missing directory is made with the first save, not before, only for the user (0700).
//   - A link to the file is kept: the file it points to is replaced, in one step, in its directory.
//     It gets mode 0600.
package draft

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jC3rny/pforte/internal/rules"
)

var (
	// ErrMissing: there is no draft yet.
	ErrMissing = errors.New("there is no draft yet")
	// ErrChanged: another program changed the file since it was read.
	ErrChanged = errors.New("the draft was changed by another program")
)

const (
	maxLinks   = 40
	maxBackups = 1000
)

// Name is the file name of the draft when the user names none.
const Name = "rules.json"

// Locate returns the path of a file in the config directory of pforte. A relative XDG_CONFIG_HOME is
// ignored, as its specification asks.
func Locate(xdgConfigHome, home, name string) (string, error) {
	switch {
	case filepath.IsAbs(xdgConfigHome):
		return filepath.Join(xdgConfigHome, "pforte", name), nil
	case filepath.IsAbs(home):
		return filepath.Join(home, ".config", "pforte", name), nil
	}
	return "", errors.New("HOME is not set, name the draft with --draft <path>")
}

// File is the draft on the disk and what was last seen of it.
type File struct {
	path   string
	exists bool
	seen   []byte
}

// New names the draft. Nothing is read yet.
func New(path string) *File { return &File{path: path} }

// Path is the path as the user knows it.
func (f *File) Path() string { return f.path }

// Exists reports whether there was a file when it was last read or written.
func (f *File) Exists() bool { return f.exists }

// SHA256 is the hash in hex of the content that was last read or written.
func (f *File) SHA256() string {
	sum := sha256.Sum256(f.seen)
	return hex.EncodeToString(sum[:])
}

// Load reads and checks the draft. The error is ErrMissing, or says what is wrong with the file.
func (f *File) Load() (rules.Set, error) {
	f.exists, f.seen = false, nil
	data, err := f.read()
	if errors.Is(err, fs.ErrNotExist) {
		return rules.Set{}, ErrMissing
	}
	f.exists, f.seen = true, data
	if err != nil {
		return rules.Set{}, reason(err)
	}
	return rules.Decode(data)
}

// Changed reports whether the file differs from what was last read or written.
func (f *File) Changed() bool {
	same, err := f.same()
	return err != nil || !same
}

func (f *File) same() (bool, error) {
	data, err := f.read()
	if errors.Is(err, fs.ErrNotExist) {
		return !f.exists, nil
	}
	return f.exists && bytes.Equal(data, f.seen), err
}

// Save writes the draft, unless somebody else changed it: then the error is ErrChanged.
func (f *File) Save(set rules.Set) error {
	data, err := rules.Encode(set)
	if err != nil {
		return err
	}
	same, err := f.same()
	switch {
	case err != nil:
		return reason(err)
	case !same:
		return ErrChanged
	}
	return reason(f.write(data))
}

// Replace writes the draft over whatever is there and keeps that as a backup beside it. It returns
// the path of the backup, empty when there was no file.
func (f *File) Replace(set rules.Set) (string, error) {
	data, err := rules.Encode(set)
	if err != nil {
		return "", err
	}
	backup, err := f.backup()
	if err != nil {
		return "", fmt.Errorf("cannot keep a backup, nothing was changed: %w", reason(err))
	}
	return backup, reason(f.write(data))
}

// reason leaves out the path, which the user knows and which may be longer than the message can be.
func reason(err error) error {
	var path *fs.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return path.Err
	case errors.As(err, &link):
		return link.Err
	}
	return err
}

// backup gives the file a second name. Unlike a rename this never overwrites an older backup, works
// for a file that cannot be read, and leaves the draft in its place until write replaces it.
func (f *File) backup() (string, error) {
	target, err := f.Resolve()
	if err != nil {
		return "", err
	}
	for n := 1; n <= maxBackups; n++ {
		name := fmt.Sprintf("%s.bak.%d", target, n)
		err = os.Link(target, name)
		switch {
		case err == nil:
			return name, nil
		case errors.Is(err, fs.ErrNotExist):
			return "", nil
		case !errors.Is(err, fs.ErrExist):
			return "", err
		}
	}
	return "", err
}

// Resolve follows a link in place of the file, also when it points to a file that does not exist
// yet. pfortectl gets this path, because it does not accept a link.
func (f *File) Resolve() (string, error) {
	path, err := filepath.Abs(f.path)
	if err != nil {
		return "", err
	}
	for range maxLinks {
		// ".." in a link counts from the real directory.
		if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
			path = filepath.Join(dir, filepath.Base(path))
		}
		target, err := os.Readlink(path)
		if err != nil {
			return path, nil // not a link, or missing: reading and writing report the rest
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return "", errors.New("too many symbolic links")
}

func (f *File) read() (data []byte, err error) {
	path, err := f.Resolve()
	if err != nil {
		return nil, err
	}
	// Before the open, which would wait for the writer of a named pipe.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("it is not a regular file")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	file, err := root.Open(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	// One byte more than allowed, so that Decode notices a file that is too large.
	return io.ReadAll(io.LimitReader(file, rules.MaxFileBytes+1))
}

func (f *File) write(data []byte) error {
	path, err := f.Resolve()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp.*") // mode 0600
	if err != nil {
		return err
	}
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	f.exists, f.seen = true, data
	return nil
}
