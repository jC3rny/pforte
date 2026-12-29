// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/jC3rny/pforte/internal/helper/runstate"
)

const stranger = 1234

func TestDraftMustBeTheReviewedOne(t *testing.T) {
	m := newMachine(t)
	path := m.draft(blockHost)
	hash := runstate.Hash([]byte(m.read("draft.json")))
	m.run(exitFailed, []string{"apply", path, "--sha256", strings.Repeat("0", 64)}, "its SHA-256 differs")
	m.run(exitFailed, []string{"apply", "--sha256=x", path}, "its SHA-256 differs")
	m.isEmpty()
	for _, given := range []string{hash, strings.ToUpper(hash)} {
		m.start("apply", path, "--sha256", given).asked().answer("yes\n").ends(exitOK)
	}
}

func TestDraftsThatAreRefused(t *testing.T) {
	for name, c := range map[string]struct {
		make func(m *machine, path string)
		want string
	}{
		"link": {func(m *machine, path string) {
			m.must(os.Rename(path, path+".real"))
			m.must(os.Symlink(path+".real", path))
		}, "is a symbolic link"},
		"foreign owner": {func(m *machine, path string) { m.must(os.Chown(path, stranger, 0)) }, "belongs to user 1234"},
		"too large":     {func(m *machine, path string) { m.must(os.Truncate(path, 1<<20+1)) }, "is too large"},
		"named pipe": {func(m *machine, path string) {
			m.must(os.Remove(path))
			m.must(syscall.Mkfifo(path, 0o600))
		}, "is not a regular file"},
		"missing": {func(m *machine, path string) { m.must(os.Remove(path)) }, "no such file"},
		"invalid": {func(m *machine, path string) { m.must(os.WriteFile(path, []byte(`{"secret":1}`), 0o600)) }, "the draft is not valid"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			path := m.draft(blockHost)
			c.make(m, path)
			p := m.run(exitFailed, []string{"apply", path}, c.want)
			if strings.Contains(p.output(), "secret") {
				t.Errorf("the content of the file was printed:\n%s", p.output())
			}
			m.isEmpty()
		})
	}
}

func TestDraftOfTheCallerIsAccepted(t *testing.T) {
	m := newMachine(t)
	m.Caller = []uint32{stranger}
	m.configure()
	path := m.draft(blockHost)
	m.must(os.Chown(path, stranger, 0))
	m.start("apply", path).asked().answer("yes\n").ends(exitOK)
}

func TestConfirmedFilesMustBelongToRoot(t *testing.T) {
	for _, name := range []string{"rules.json", "addresses.json"} {
		for kind, change := range map[string]func(m *machine, path string){
			"link": func(m *machine, path string) {
				m.must(os.Rename(path, m.path("etc/real")))
				m.must(os.Symlink(m.path("etc/real"), path))
			},
			"foreign owner":      func(m *machine, path string) { m.must(os.Chown(path, stranger, 0)) },
			"writable by others": func(m *machine, path string) { m.must(syscall.Chmod(path, 0o666)) },
		} {
			t.Run(name+" "+kind, func(t *testing.T) {
				m := newMachine(t)
				m.confirm(blockHost)
				m.run(exitOK, []string{"off"})
				change(m, m.path("etc/pforte/"+name))
				m.run(exitFailed, []string{"boot"}, name)
				if s := m.state(); s.Rules != "" {
					t.Errorf("loaded: %q", s.Rules)
				}
			})
		}
	}
}

func TestUnsafePlacesAreRefused(t *testing.T) {
	for name, c := range map[string]struct {
		change func(m *machine)
		want   string
	}{
		"program writable by others": {func(m *machine) {
			// Not the shared test program itself: the change must stay in this machine.
			m.ownCopy()
			m.must(syscall.Chmod(m.path("usr/local/libexec/pfortectl"), 0o775))
		}, "is writable by others: sudo chmod go-w"},
		"program of a user": {func(m *machine) {
			m.ownCopy()
			m.must(os.Chown(m.path("usr/local/libexec/pfortectl"), stranger, 0))
		}, "belongs to user 1234"},
		"directory writable by others": {func(m *machine) { m.must(syscall.Chmod(m.path("usr/local"), 0o777)) }, "usr/local"},
		"directory of a user":          {func(m *machine) { m.must(os.Chown(m.path("usr/local/libexec"), stranger, 0)) }, "belongs to user 1234"},
		"rules writable by others":     {func(m *machine) { m.must(syscall.Chmod(m.path("etc/pforte"), 0o777)) }, "the confirmed rules must not be changeable"},
		"rules in a link": {func(m *machine) {
			m.must(os.Rename(m.path("etc/pforte"), m.path("etc/real")))
			m.must(os.Symlink(m.path("etc/real"), m.path("etc/pforte")))
		}, "is a symbolic link"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			previous(m)
			draft := m.draft(blockHost)
			calls, err := m.pf.Calls()
			m.must(err)
			c.change(m)
			for _, args := range [][]string{{"apply", draft}, {"boot"}, {"refresh"}, {"off"}, {"status"}, {"uninstall", "--yes"}} {
				m.run(exitFailed, args, c.want)
			}
			after, err := m.pf.Calls()
			m.must(err)
			if len(after) != len(calls) {
				t.Errorf("pfctl was called: %v", after[len(calls):])
			}
		})
	}
}

// ownCopy replaces the link to the test program by a copy.
func (m *machine) ownCopy() {
	m.t.Helper()
	dir, err := os.OpenRoot(filepath.Dir(m.path("usr/local/libexec/pfortectl")))
	m.must(err)
	defer func() { _ = dir.Close() }()
	data, err := dir.ReadFile("pfortectl")
	m.must(err)
	m.must(dir.Remove("pfortectl"))
	syscall.ForkLock.RLock() // see machine.script
	defer syscall.ForkLock.RUnlock()
	m.must(dir.WriteFile("pfortectl", data, 0o755))
}

func TestRuntimeStateOfAStrangerIsRefused(t *testing.T) {
	m := newMachine(t)
	m.must(os.Mkdir(m.path("run/pforte"), 0o700))
	m.must(os.Chown(m.path("run/pforte"), stranger, 0))
	m.run(exitFailed, []string{"apply", m.draft(blockHost)}, "belongs to user 1234")
	m.isEmpty()
}
