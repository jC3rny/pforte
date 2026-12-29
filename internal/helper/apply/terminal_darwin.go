// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"errors"
	"reflect"
	"syscall"
)

// inputQueue is the argument of TIOCFLUSH, FREAD. The kernel wants its address. A package variable
// never moves, so the address stays right without package unsafe.
var inputQueue int32 = 1

// flushTerminal discards the input that nobody has read yet, like tcflush with TCIFLUSH.
func flushTerminal(fd uintptr) error {
	address := reflect.ValueOf(&inputQueue).Pointer()
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCFLUSH, address); errno != 0 {
		return errno
	}
	return nil
}

// notATerminal tells what other character devices answer, /dev/null for example.
func notATerminal(err error) bool {
	return errors.Is(err, syscall.ENOTTY) || errors.Is(err, syscall.ENODEV)
}

func selectRead(fd int, set *syscall.FdSet, timeout *syscall.Timeval) error {
	return syscall.Select(fd+1, set, nil, nil, timeout)
}
