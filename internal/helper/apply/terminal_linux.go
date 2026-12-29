// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package apply

import (
	"errors"
	"syscall"
)

// Only for running the tests on linux.

const tcflsh = 0x540b // TCFLSH, not in package syscall

func flushTerminal(fd uintptr) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, tcflsh, syscall.TCIFLUSH); errno != 0 {
		return errno
	}
	return nil
}

func notATerminal(err error) bool { return errors.Is(err, syscall.ENOTTY) }

func selectRead(fd int, set *syscall.FdSet, timeout *syscall.Timeval) error {
	_, err := syscall.Select(fd+1, set, nil, nil, timeout)
	return err
}
