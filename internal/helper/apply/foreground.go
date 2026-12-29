// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"

	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/helper/rollback"
	"github.com/jC3rny/pforte/internal/helper/runstate"
	"github.com/jC3rny/pforte/internal/pf"
)

// orphanWait is how long the takeover waits for a pfctl of a dead watchdog. It gets SIGKILL first.
const orphanWait = 15 * time.Second

// dog is the running watchdog, seen from the foreground process.
type dog struct {
	cmd      *exec.Cmd
	commands *os.File
	events   <-chan event
	alive    *os.File
}

func startWatchdog(h *host.Host, lock *os.File) (*dog, error) {
	var ours, theirs [3]*os.File
	closeAll := func(files [3]*os.File) {
		for _, file := range files {
			if file != nil {
				_ = file.Close()
			}
		}
	}
	for i := range ours {
		reader, writer, err := os.Pipe()
		if err != nil {
			closeAll(ours)
			closeAll(theirs)
			return nil, err
		}
		ours[i], theirs[i] = reader, writer
	}
	ours[0], theirs[0] = theirs[0], ours[0] // commands go the other way
	cmd := &exec.Cmd{
		Path:        h.Self[0],
		Args:        append(slices.Clone(h.Self), WatchdogCommand),
		Dir:         "/",
		Env:         []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"},
		ExtraFiles:  append([]*os.File{lock}, theirs[:]...), // in the order of the descriptors in protocol.go
		SysProcAttr: &syscall.SysProcAttr{Setsid: true},
	}
	err := cmd.Start()
	closeAll(theirs)
	if err != nil {
		closeAll(ours)
		return nil, err
	}
	return &dog{cmd, ours[0], receive(ours[1]), ours[2]}, nil
}

// kill ends the watchdog and its pfctl. The number of the process cannot belong to another one,
// because the process was not waited for yet.
func (d *dog) kill() error {
	_ = syscall.Kill(-d.cmd.Process.Pid, syscall.SIGKILL)
	_ = d.cmd.Process.Kill()
	_ = d.cmd.Wait()
	gone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, d.alive)
		close(gone)
	}()
	select {
	case <-gone:
		return nil
	case <-time.After(orphanWait):
		return errors.New("a pfctl of the watchdog is still running")
	}
}

type foreground struct {
	h         *host.Host
	pf        *pf.Client
	state     *runstate.State
	job       rollback.Job
	dog       *dog
	in        io.Reader
	talk      talk
	advice    string // how to test the new rules
	decided   bool   // the watchdog has its answer
	committed bool
}

func (f *foreground) run(ctx context.Context, signals <-chan os.Signal) error {
	length := f.h.Timing.Countdown
	limit := time.After(length + f.h.Timing.Grace)
	var answers <-chan string
	var reminder <-chan time.Time
	var end time.Time
	for {
		select {
		case e, ok := <-f.dog.events:
			if !ok {
				return f.takeOver(ctx, "the watchdog ended unexpectedly")
			}
			switch e.Kind {
			case eventLoaded:
				if f.decided {
					continue
				}
				if err := discardInput(f.in); err != nil {
					f.talk.say("No answer can be read, rolling back: %v.", err)
					f.decide(wordRollback)
					continue
				}
				if err := f.talk.ask(f.advice, length, e.Ends); err != nil {
					f.decide(wordRollback) // nobody can see the question
					continue
				}
				answers = readAnswer(f.in)
				end = time.Now().Add(length)
				reminder = time.After(length / 3)
			case eventCommitted:
				f.committed = true
				f.talk.narrate("Confirmed. The new rules are saved and come back after a restart.")
			case eventFinished:
				_ = f.dog.cmd.Wait() // so that the lock is free when this command ends
				return f.finish(e)
			}
		case answer := <-answers:
			answers, reminder = nil, nil
			if answer == answerYes {
				f.decide(wordCommit)
			} else {
				f.talk.narrate("Not confirmed, rolling back.")
				f.decide(wordRollback)
			}
		case <-signals:
			if !f.decided {
				f.talk.narrate("\nInterrupted, rolling back.")
				f.decide(wordRollback)
			}
			answers, reminder = nil, nil
		case <-reminder:
			left := time.Until(end)
			f.talk.narrate("%d seconds left.", int(left.Seconds()+0.5))
			reminder = nil
			if left > length/2 {
				reminder = time.After(length / 3)
			}
		case <-limit:
			return f.takeOver(ctx, "the watchdog did not answer")
		}
	}
}

// decide passes the answer on, once. If the watchdog is gone, its events end and run takes over.
func (f *foreground) decide(word string) {
	if f.decided {
		return
	}
	f.decided = true
	_, _ = io.WriteString(f.dog.commands, word+"\n")
}

func (f *foreground) finish(e event) error {
	for _, note := range e.Notes {
		f.talk.say("Note: %s.", note)
	}
	switch e.Outcome {
	case runstate.OutcomeConfirmed:
		return nil
	case runstate.OutcomeRolledBack:
		return &Unconfirmed{e.Reason}
	default:
		return &rollback.Stuck{Reason: e.Reason, Command: e.Command, Repair: report.RepairRestore}
	}
}

// takeOver ends the apply when the watchdog cannot. This process has the lock too, so nobody else has
// changed anything in between. First every pfctl of the watchdog must be gone: a late one could load
// the new rules again after the restore.
func (f *foreground) takeOver(ctx context.Context, reason string) error {
	if err := f.dog.kill(); err != nil {
		f.talk.say("Warning: %v.", err)
	}
	if f.committed || rollback.Committed(f.h, f.job) {
		notes := []string{reason + " after the rules were saved, connections that are already open may continue"}
		if err := rollback.FinishCommitted(ctx, f.pf, f.state, f.job); err != nil {
			notes = append(notes, "could not update the state: "+err.Error())
		}
		_ = f.state.SetResult(runstate.Result{Time: f.h.Now(), Outcome: runstate.OutcomeConfirmed})
		return f.finish(event{Outcome: runstate.OutcomeConfirmed, Notes: notes})
	}
	return f.finish(restore(ctx, f.h, f.pf, f.state, f.job, reason))
}
