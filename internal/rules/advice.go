// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

// Advice says how to find out during the countdown whether the enabled rules of the set lock the user
// out. Each direction needs a test of its own: a connection to this machine proves nothing about
// outbound rules.
func Advice(s Set) string {
	var in, out bool
	for _, r := range s.Rules {
		if r.State != Enabled {
			continue
		}
		in = in || r.Direction == In
		out = out || r.Direction == Out
	}
	switch {
	case in && out:
		return "Open a NEW connection to this machine now, for example a second ssh session, and a NEW one from it to something that must keep working."
	case in:
		return "Open a NEW connection to this machine now, for example a second ssh session."
	case out:
		return "Open a NEW connection from this machine now, to something that must keep working."
	default:
		return "Open a NEW connection now that must keep working, to this machine or from it."
	}
}
