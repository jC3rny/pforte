#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Prints the licence texts of the Go standard library and of every module that is linked into the
# darwin binaries. Fails when a module has no licence file.
# Usage: licenses.sh <binary>...   (names of directories under cmd/)
# Runs in the build container (make lint, make dist); the texts come from the module cache.
set -eu

[ "$#" -gt 0 ] || { echo "licenses: no binary given" >&2; exit 2; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# print <title> <directory>: all licence, notice and patent files at the top of the directory.
print() {
    find "$2" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \
        -o -iname 'patents*' \) | LC_ALL=C sort >"$work/files"
    if ! grep -qiE '/(licen[cs]e|copying)[^/]*$' "$work/files"; then
        echo "licenses: $1 has no licence file" >&2
        exit 1
    fi
    while IFS= read -r file; do
        printf '%s\n%s - %s\n%s\n\n' "$line" "$1" "${file##*/}" "$line"
        cat "$file"
        printf '\n\n'
    done <"$work/files"
}
line='================================================================================'

for arch in arm64 amd64; do
    for name in "$@"; do
        CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go list -deps \
            -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}' \
            "./cmd/$name" >>"$work/all"
    done
done
LC_ALL=C sort -u "$work/all" | grep . >"$work/modules" || true # none at all is fine

printf 'pforte contains the software listed here, under the licences that follow.\n\n'
printf 'Go standard library %s\n' "$(go env GOVERSION)"
cut -f 1 "$work/modules"
printf '\n\n'
print "Go standard library" "$(go env GOROOT)"
while IFS="$(printf '\t')" read -r module dir; do
    print "$module" "$dir"
done <"$work/modules"
echo "licenses: $(grep -c . "$work/modules" || true) modules and the standard library" >&2
