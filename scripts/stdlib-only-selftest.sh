#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Proves that stdlib-only.sh notices a violation: a throwaway module whose tool reaches a foreign
# module through an internal package must fail, the same module without that import must pass.
# Runs in the build container (make lint) and writes only to a temporary directory there.
set -eu

check=$(cd "$(dirname "$0")" && pwd)/stdlib-only.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/foreign" "$work/main/cmd/tool" "$work/main/internal/part"

printf 'module example.com/foreign\n' >"$work/foreign/go.mod"
printf 'package foreign\n' >"$work/foreign/foreign.go"
cd "$work/main"
printf 'module example.com/main\n\nrequire example.com/foreign v0.0.0\n\n' >go.mod
printf 'replace example.com/foreign => ../foreign\n' >>go.mod
printf 'package main\n\nimport _ "example.com/main/internal/part"\n\nfunc main() {}\n' >cmd/tool/main.go

printf 'package part\n\nimport _ "net/netip"\n' >internal/part/part.go
"$check" ./cmd/tool

printf 'package part\n\nimport _ "example.com/foreign"\n' >internal/part/part.go
if output=$("$check" ./cmd/tool 2>&1); then
    echo "stdlib-only-selftest: the violation was not noticed" >&2
    exit 1
fi
case $output in
    *"depends on example.com/foreign"*) echo "stdlib-only-selftest: a violation is noticed" ;;
    *)
        echo "stdlib-only-selftest: failed for another reason: $output" >&2
        exit 1
        ;;
esac
