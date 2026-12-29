// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// place makes <top>/real/dir/file and <top>/link -> real, as /etc is on macOS.
func place(t *testing.T) (top, file string) {
	t.Helper()
	top = t.TempDir()
	must(t, os.MkdirAll(filepath.Join(top, "real/dir"), 0o750))
	must(t, os.WriteFile(filepath.Join(top, "real/dir/file"), []byte("text"), 0o600))
	must(t, os.Symlink("real", filepath.Join(top, "link")))
	return top, filepath.Join(top, "link/dir/file")
}

func TestCheckOwned(t *testing.T) {
	const stranger = 1234
	for name, c := range map[string]struct {
		change func(top string) error
		want   string
	}{
		"safe":                     {func(string) error { return nil }, ""},
		"file of a stranger":       {func(top string) error { return os.Chown(top+"/real/dir/file", stranger, 0) }, "belongs to user 1234"},
		"file writable by group":   {func(top string) error { return syscall.Chmod(top+"/real/dir/file", 0o660) }, "is writable by others"},
		"parent of a stranger":     {func(top string) error { return os.Chown(top+"/real/dir", stranger, 0) }, "belongs to user 1234"},
		"link of a stranger":       {func(top string) error { return os.Lchown(top+"/link", stranger, 0) }, "belongs to user 1234"},
		"behind the link writable": {func(top string) error { return syscall.Chmod(top+"/real", 0o777) }, "is writable by others"},
		"top writable":             {func(top string) error { return syscall.Chmod(top, 0o777) }, "is writable by others"},
		"file is a link": {func(top string) error {
			return errors.Join(os.Rename(top+"/real/dir/file", top+"/real/dir/x"), os.Symlink("x", top+"/real/dir/file"))
		}, "is a symbolic link"},
	} {
		t.Run(name, func(t *testing.T) {
			top, file := place(t)
			must(t, c.change(top))
			err := CheckOwned(top, file, 0)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("got %v, want %q", err, c.want)
			}
		})
	}
	if err := CheckOwned("/", "/nonexistent/file", 0); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestStagedFileReplacesOnlyOnCommit(t *testing.T) {
	path := t.TempDir()
	dir := NewDir(path, 0)
	must(t, dir.Write("a", []byte("old"), 0o600))
	before, err := dir.ID("a")
	must(t, err)
	staged, err := dir.Stage("a", []byte("new"), 0o644)
	must(t, err)
	if got, err := dir.Read("a", 10); err != nil || string(got) != "old" {
		t.Errorf("before the commit: %q, %v", got, err)
	}
	must(t, staged.Commit())
	must(t, staged.Discard())
	if got, err := dir.Read("a", 10); err != nil || string(got) != "new" {
		t.Errorf("after the commit: %q, %v", got, err)
	}
	if after, err := dir.ID("a"); err != nil || after == before {
		t.Errorf("the ID did not change: %v", err)
	}
	if _, err := dir.Read("a", 2); err == nil {
		t.Error("read more than the limit")
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) != 1 {
		t.Errorf("left: %v, %v", entries, err)
	}
}

func TestDirMustBeSafe(t *testing.T) {
	path := t.TempDir()
	must(t, syscall.Chmod(path, 0o777))
	if err := NewDir(path, 0).Write("a", nil, 0o600); err == nil {
		t.Error("wrote into a directory that others can change")
	}
	if err := NewDir(path, 0).Create(0o700); err == nil {
		t.Error("accepted an unsafe directory")
	}
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(t.TempDir(), link))
	if err := NewDir(link, 0).Create(0o700); err == nil {
		t.Error("accepted a link")
	}
}

func TestPurge(t *testing.T) {
	path := t.TempDir()
	for _, name := range []string{"a", "a.tmp.12", "b.tmp.3", "abc", "c"} {
		must(t, os.WriteFile(filepath.Join(path, name), nil, 0o600))
	}
	must(t, NewDir(path, 0).Purge([]string{"a", "b"}))
	entries, err := os.ReadDir(path)
	must(t, err)
	if len(entries) != 2 || entries[0].Name() != "abc" || entries[1].Name() != "c" {
		t.Errorf("left: %v", entries)
	}
}
