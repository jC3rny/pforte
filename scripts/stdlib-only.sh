#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Fails when a package pulls in anything outside the Go standard library and the internal packages
# of this module. Usage: stdlib-only.sh <package>. Runs in the build container (make lint).
set -eu

package=$1
module=$(go list -m)
self=$(go list "$package")
rc=0
for arch in arm64 amd64; do
    foreign=$(CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go list -deps \
        -f '{{if not .Standard}}{{.ImportPath}}{{end}}' "$package")
    # Import paths contain no spaces, so splitting into words is safe.
    for path in $foreign; do
        case $path in
            "$self" | "$module"/internal/*) ;;
            *)
                echo "stdlib-only: $package ($arch) depends on $path" >&2
                rc=1
                ;;
        esac
    done
done
[ "$rc" -ne 0 ] || echo "stdlib-only: $package is clean"
exit "$rc"
