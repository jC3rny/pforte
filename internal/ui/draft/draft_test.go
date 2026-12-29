// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package draft

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jC3rny/pforte/internal/rules"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestLocate(t *testing.T) {
	for _, c := range [][3]string{
		{"/x", "/home/user", "/x/pforte/rules.json"},
		{"", "/home/user", "/home/user/.config/pforte/rules.json"},
		{"relative", "/home/user", "/home/user/.config/pforte/rules.json"},
		{"", "", ""},
	} {
		got, err := Locate(c[0], c[1], Name)
		if got != c[2] || (err == nil) != (c[2] != "") {
			t.Errorf("Locate(%q, %q) = %q, %v", c[0], c[1], got, err)
		}
	}
}

func TestSaveMakesPrivateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "rules.json")
	f := New(path)
	if _, err := f.Load(); !errors.Is(err, ErrMissing) {
		t.Fatalf("got %v", err)
	}
	if err := f.Save(rules.Set{}); err != nil {
		t.Fatal(err)
	}
	file, err := os.Stat(path)
	if err != nil || file.Mode().Perm() != 0o600 {
		t.Errorf("file: %v %v", file.Mode(), err)
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil || dir.Mode().Perm() != 0o700 {
		t.Errorf("directory: %v %v", dir.Mode(), err)
	}
	if n := names(t, filepath.Dir(path)); n != 1 {
		t.Errorf("%d files, a temporary one was left", n)
	}
	if err := f.Save(rules.Set{}); err != nil { // its own write is not a change by another program
		t.Error(err)
	}
}

func TestSaveThroughLinks(t *testing.T) {
	for name, exists := range map[string]bool{"to a file": true, "to nothing yet": false} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			dotfiles := filepath.Join(home, "dotfiles", "deep")
			if err := os.MkdirAll(dotfiles, 0o700); err != nil {
				t.Fatal(err)
			}
			// The directory is a link too, so ".." of the second link counts from the real one.
			if err := os.Symlink(dotfiles, filepath.Join(home, "config")); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dotfiles, "rules.json")
			if err := os.Symlink("../target.json", link); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(home, "dotfiles", "target.json")
			if exists {
				write(t, target, `{"version": 1, "rules": []}`)
			}
			f := New(filepath.Join(home, "config", "rules.json"))
			if _, err := f.Load(); exists != (err == nil) {
				t.Fatal(err)
			}
			if err := f.Save(rules.Set{}); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Error("the link was replaced")
			}
			if info, err := os.Lstat(target); err != nil || !info.Mode().IsRegular() {
				t.Errorf("the target was not written: %v", err)
			}
		})
	}
}

func TestSaveRefusesForeignChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	f := New(path)
	_, _ = f.Load()
	write(t, path, "theirs") // appeared
	if err := f.Save(rules.Set{}); !errors.Is(err, ErrChanged) {
		t.Errorf("got %v", err)
	}
	write(t, path+".bak.1", "older backup")
	backup, err := f.Replace(rules.Set{})
	if err != nil || filepath.Base(backup) != "rules.json.bak.2" {
		t.Errorf("backup %q, %v", backup, err)
	}
	if data, _ := fs.ReadFile(os.DirFS(filepath.Dir(path)), "rules.json.bak.2"); string(data) != "theirs" {
		t.Errorf("backup holds %q", data)
	}
	if err := os.Remove(path); err != nil { // disappeared
		t.Fatal(err)
	}
	if err := f.Save(rules.Set{}); !errors.Is(err, ErrChanged) {
		t.Errorf("got %v", err)
	}
}

func TestLoadRefuses(t *testing.T) {
	dir := t.TempDir()
	pipe, loop, large := filepath.Join(dir, "pipe"), filepath.Join(dir, "loop"), filepath.Join(dir, "large")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop", loop); err != nil {
		t.Fatal(err)
	}
	write(t, large, string(make([]byte, rules.MaxFileBytes+10)))
	for _, path := range []string{dir, pipe, loop, large} {
		if _, err := New(path).Load(); err == nil || errors.Is(err, ErrMissing) {
			t.Errorf("%s: got %v", filepath.Base(path), err)
		}
	}
	if _, err := New(dir).Replace(rules.Set{}); err == nil {
		t.Error("a directory was replaced")
	}
}
