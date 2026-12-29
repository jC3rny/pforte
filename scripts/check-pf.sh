#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Lets the pfctl of macOS parse what pforte renders: the golden samples, and the output of the built
# pfortectl for the samples without host names. Only parses (pfctl -n): loads nothing, needs no root.
# Usage: check-pf.sh <directory with the binaries>   (make check-pf, after make build)
# Exits with 0 when pf accepts all samples, 1 when not, 2 when it cannot run.
# Runs under macOS /bin/bash 3.2.
set -uo pipefail

die() { printf 'check-pf: %s\n' "$1" >&2; exit 2; }

[ "$#" -eq 1 ] || die "usage: check-pf.sh <directory with the binaries>"
[ "$(uname -s)" = Darwin ] || die "needs macOS, this is $(uname -s)"
case $(uname -m) in
    arm64) arch=arm64 ;;
    x86_64) arch=amd64 ;;
    *) die "unknown architecture $(uname -m)" ;;
esac
helper="$1/pfortectl-darwin-$arch"
[ -x "$helper" ] || die "$helper is missing or not executable, run make build first"
samples="$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)/internal/render/testdata"

parsed=0 rendered=0 failed=0

# parse <title> <file or ->: the same options as internal/pf uses.
parse() {
    local output
    if ! output=$(/sbin/pfctl -a com.apple/900.pforte -o none -n -f "$2" 2>&1); then
        printf 'FAIL %s\n%s\n' "$1" "$output"
        failed=$((failed + 1))
        return
    fi
    printf 'ok   %s\n' "$1"
}

for file in "$samples"/*.conf; do
    [ -f "$file" ] || continue # the pattern itself, when nothing matches
    parse "${file##*/}" "$file"
    parsed=$((parsed + 1))
done
for file in "$samples"/*.json; do
    [ -f "$file" ] || continue
    # The names in the samples do not exist, so pfortectl could not resolve them.
    if grep -q 'example\.com' "$file"; then
        printf 'skip %s (has host names)\n' "${file##*/}"
        continue
    fi
    if text=$("$helper" check "$file"); then
        # Without the comments that name the rules: pf never gets those.
        parse "${file##*/} through pfortectl check" - <<<"$(grep -v '^# rule ' <<<"$text")"
    else
        printf 'FAIL %s: pfortectl check refused it\n' "${file##*/}"
        failed=$((failed + 1))
    fi
    rendered=$((rendered + 1))
done

printf 'check-pf: %d golden files, %d rendered now, %d failed\n' "$parsed" "$rendered" "$failed"
if [ "$parsed" -eq 0 ] || [ "$rendered" -eq 0 ]; then
    die "there were no samples to check"
fi
[ "$failed" -eq 0 ]
