#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Runs all tests with the race detector and prints how many passed, failed and were skipped
# (subtests included). Runs in the build container (make test).
set -eu

log=$(mktemp)
tools=$(mktemp -d)
trap 'rm -rf "$log" "$tools"' EXIT
# The stand-ins for pfctl and launchctl, without the race detector because they start very often.
go test -c -o "$tools/tools" ./cmd/pfortectl
export PFORTE_TEST_TOOLS="$tools/tools"
status=0
go test -race -count=1 -v ./... >"$log" 2>&1 || status=$?

count() { grep -c "^ *--- $1:" "$log" || true; }

if [ "$status" -eq 0 ]; then
    grep -E '^(ok|\?)|^ *--- SKIP:' "$log" || true
else
    grep -vE '^ *(=== |--- PASS:)' "$log" || true
fi
passed=$(count PASS)
echo "tests: $passed passed, $(count FAIL) failed, $(count SKIP) skipped"
if [ "$status" -eq 0 ] && [ "$passed" -eq 0 ]; then
    echo "tests: nothing ran" >&2
    exit 1
fi
exit "$status"
