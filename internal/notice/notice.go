// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package notice holds the version, copyright and license notice that both binaries show.
package notice

import "fmt"

const (
	Copyright = "Copyright (C) 2026 Jan Černý"
	License   = "AGPL-3.0-only"
	Warranty  = "This program comes with ABSOLUTELY NO WARRANTY."
	SourceURL = "https://github.com/jC3rny/pforte"
)

// version is set by the build: -ldflags "-X github.com/jC3rny/pforte/internal/notice.version=...".
var version = "dev"

// Version returns the version the binary was built with, "dev" when none was given.
func Version() string { return version }

// Text returns the notice for the named binary: several lines, the last one ends with a newline.
func Text(binary string) string {
	return fmt.Sprintf("%s %s\n%s\nLicense: %s\n%s\nSource: %s\n",
		binary, version, Copyright, License, Warranty, SourceURL)
}
