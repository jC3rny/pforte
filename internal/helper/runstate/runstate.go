// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package runstate keeps what is only true until the next restart: the lock, the pf token, which
// rules were loaded and how the last apply ended. The files are root-only.
package runstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/jC3rny/pforte/internal/helper/files"
	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/pf"
)

const (
	lockFile    = "lock"
	sessionFile = "session"
	tokenFile   = "token"
	loadedFile  = "loaded.json"
	resultFile  = "last-apply.json"

	maxSmallFile = 64 << 10
)

// ErrBusy means that another command holds the lock.
var ErrBusy = errors.New("another pfortectl command is changing the firewall, or waits for a confirmation; try again when it has ended")

// State gives access to the files. Changing them needs the lock.
type State struct {
	dir  files.Dir
	lock *os.File
}

// Lock takes the lock or fails at once with ErrBusy. It is released when every process that got
// [State.LockFile] has ended. State from before a restart is removed.
func Lock(h *host.Host) (*State, error) {
	dir := h.Runtime()
	if err := dir.Create(0o700); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(dir.Path(lockFile),
		syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the lock: %w", err)
	}
	s := &State{dir, os.NewFile(uintptr(fd), dir.Path(lockFile))}
	if err := s.acquire(); err != nil {
		return nil, errors.Join(err, s.lock.Close())
	}
	if !s.current(h.BootID) {
		for _, name := range Files() {
			if name != lockFile {
				if err := dir.Remove(name); err != nil {
					return nil, errors.Join(err, s.lock.Close())
				}
			}
		}
		if err := dir.Write(sessionFile, []byte(h.BootID), 0o600); err != nil {
			return nil, errors.Join(err, s.lock.Close())
		}
	}
	return s, nil
}

// Adopt takes over the lock that a parent process holds and passed on as file.
func Adopt(h *host.Host, file *os.File) (*State, error) {
	s := &State{h.Runtime(), file}
	return s, s.acquire()
}

// acquire locks the open file and checks that it still is the lock file. The lock belongs to the open
// file, not to the process, so it is a no-op for a file that came from the process holding the lock.
func (s *State) acquire() error {
	opened, err := s.lock.Stat()
	if err != nil {
		return err
	}
	err = syscall.Flock(int(s.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	named, err := os.Lstat(s.dir.Path(lockFile))
	if err != nil || !os.SameFile(opened, named) {
		return ErrBusy // uninstall has just removed it
	}
	return nil
}

// Peek gives read access without the lock. It is nil when there is no state since the last restart.
func Peek(h *host.Host) *State {
	s := &State{dir: h.Runtime()}
	if !s.current(h.BootID) {
		return nil
	}
	return s
}

func (s *State) current(bootID string) bool {
	session, err := s.dir.Read(sessionFile, maxSmallFile)
	return err == nil && string(session) == bootID
}

// Files names all files that can be in the directory.
func Files() []string {
	return []string{sessionFile, tokenFile, loadedFile, resultFile, JobFile, PreviousFile, lockFile}
}

// The files of a running apply, written by package rollback.
const (
	JobFile      = "apply.json"
	PreviousFile = "previous.conf"
)

// Dir is the directory itself.
func (s *State) Dir() files.Dir { return s.dir }

// LockFile is the open lock, to be passed on to other processes.
func (s *State) LockFile() *os.File { return s.lock }

// Close releases the lock unless another process has it too.
func (s *State) Close() error { return s.lock.Close() }

// Token returns the pf token of pforte, or false when there is none.
func (s *State) Token() (pf.Token, bool, error) {
	data, err := s.dir.Read(tokenFile, maxSmallFile)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	token, err := pf.ParseToken(string(data))
	return token, err == nil, err
}

func (s *State) SetToken(token pf.Token) error {
	return s.dir.Write(tokenFile, []byte(token.String()), 0o600)
}

func (s *State) ClearToken() error { return s.dir.Remove(tokenFile) }

// Content says what pforte last did with the anchor.
type Content string

const (
	Confirmed Content = "confirmed" // loaded the confirmed rules
	Off       Content = "off"       // emptied it for the command off
)

// Loaded records what was put into the anchor. RulesSHA256 is the hash of the confirmed rules.json,
// PrintedSHA256 that of the rules as pfctl printed them right after loading. Comparing two prints
// needs no knowledge of how pfctl writes a rule.
type Loaded struct {
	Content       Content `json:"content"`
	RulesSHA256   string  `json:"rules_sha256,omitempty"`
	PrintedSHA256 string  `json:"printed_sha256,omitempty"`
}

// Hash is the form of all hashes in the state.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Confirm records that the confirmed rules were loaded and what pf shows since then.
func Confirm(rulesJSON []byte, live pf.Live) Loaded {
	return Loaded{Confirmed, Hash(rulesJSON), Hash([]byte(live.Rules))}
}

// Matches reports whether the anchor still holds the rules in rulesJSON. Tables are not compared.
func (l Loaded) Matches(rulesJSON []byte, live pf.Live) bool { return l == Confirm(rulesJSON, live) }

// Loaded returns the zero value when nothing was loaded or switched off since the last restart.
func (s *State) Loaded() (Loaded, error) {
	var loaded Loaded
	err := s.readJSON(loadedFile, &loaded)
	return loaded, err
}

func (s *State) SetLoaded(loaded Loaded) error { return s.writeJSON(loadedFile, loaded) }

// Outcome says how an apply ended.
type Outcome string

const (
	OutcomeConfirmed     Outcome = "confirmed"
	OutcomeRolledBack    Outcome = "rolled_back"
	OutcomeRestoreFailed Outcome = "restore_failed"
)

// Result is the end of the last apply. It is written for a user whose terminal went away.
type Result struct {
	Time    time.Time `json:"time"`
	Outcome Outcome   `json:"outcome"`
	Reason  string    `json:"reason,omitempty"`
}

func (s *State) Result() (Result, error) {
	var result Result
	err := s.readJSON(resultFile, &result)
	return result, err
}

func (s *State) SetResult(result Result) error { return s.writeJSON(resultFile, result) }

func (s *State) readJSON(name string, into any) error {
	data, err := s.dir.Read(name, maxSmallFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%q is damaged: %w", s.dir.Path(name), err)
	}
	return nil
}

func (s *State) writeJSON(name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.dir.Write(name, data, 0o600)
}
