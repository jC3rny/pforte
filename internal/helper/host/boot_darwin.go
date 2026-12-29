// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package host

import "syscall"

// bootSession returns an identifier that macOS makes anew at every start.
func bootSession() (string, error) { return syscall.Sysctl("kern.bootsessionuuid") }
