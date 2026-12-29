// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	answerYes = "yes"
	maxAnswer = 1024
	// quiet is how long an input that is not a terminal has to be silent before the question.
	quiet = 100 * time.Millisecond
	// maxDiscard is how long it may take until it is.
	maxDiscard = 2 * time.Second
)

// discardInput throws away what was sent before now, also a line without its end. Such text was not
// written by someone who has tried the new rules. An error means that old and new input cannot be told
// apart, and then nothing that follows is an answer.
func discardInput(in io.Reader) error {
	file, ok := in.(*os.File)
	if !ok {
		return errors.New("the input is neither a terminal nor a file")
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	conn, err := file.SyscallConn()
	if err != nil {
		return err
	}
	controlErr := conn.Control(func(fd uintptr) {
		if info.Mode()&os.ModeCharDevice != 0 {
			// Reading cannot do this for a terminal: it gives no line before its end.
			if err = flushTerminal(fd); err == nil || !notATerminal(err) {
				return
			}
		}
		err = drain(input{
			ready: func(timeout time.Duration) (bool, error) { return readable(int(fd), timeout) },
			read:  func(buffer []byte) (int, error) { return syscall.Read(int(fd), buffer) },
			now:   time.Now,
		})
	})
	return errors.Join(controlErr, err)
}

// input is a descriptor and the clock, for drain.
type input struct {
	ready func(timeout time.Duration) (bool, error) // waits until read would not block
	read  func(buffer []byte) (int, error)
	now   func() time.Time
}

// drain reads until nothing has come for a moment. The end of the input is left for the answer.
func drain(in input) error {
	buffer := make([]byte, 64<<10)
	for end := in.now().Add(maxDiscard); ; {
		ready, err := in.ready(quiet)
		if err != nil || !ready {
			return err
		}
		n, err := in.read(buffer)
		switch {
		case errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN):
		case err != nil:
			return err
		case n == 0:
			return nil
		}
		if in.now().After(end) {
			return errors.New("the input does not stop, so nothing in it can be an answer")
		}
	}
}

// readable waits until reading would not block, at most for timeout.
func readable(fd int, timeout time.Duration) (bool, error) {
	for {
		var set syscall.FdSet
		size := syscall.FD_SETSIZE / len(set.Bits)
		if fd < 0 || fd >= syscall.FD_SETSIZE {
			return false, fmt.Errorf("descriptor %d is out of range", fd)
		}
		set.Bits[fd/size] = 1 << (fd % size)
		limit := syscall.NsecToTimeval(timeout.Nanoseconds())
		err := selectRead(fd, &set, &limit)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return err == nil && set.Bits[fd/size] != 0, err
	}
}

// readAnswer reads one line. A line that ends without Enter is not an answer, and neither is one that
// comes together with more text, as from a program that writes "yes" all the time.
func readAnswer(in io.Reader) <-chan string {
	answers := make(chan string, 1)
	go func() {
		var text []byte
		for buffer := make([]byte, maxAnswer); len(text) < maxAnswer; {
			n, err := in.Read(buffer)
			text = append(text, buffer[:n]...)
			line, rest, ended := strings.Cut(string(text), "\n")
			if ended && rest == "" {
				answers <- strings.TrimSpace(line)
				return
			}
			if ended || err != nil {
				break
			}
		}
		answers <- ""
	}()
	return answers
}
