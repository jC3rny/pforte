// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package notice

import (
	"strings"
	"testing"
)

func TestTextNamesEverythingTheLicenseNeeds(t *testing.T) {
	text := Text("pfortectl")
	for _, want := range []string{"pfortectl " + Version(), Copyright, License, "NO WARRANTY", SourceURL} {
		if !strings.Contains(text, want) {
			t.Errorf("notice lacks %q:\n%s", want, text)
		}
	}
}
