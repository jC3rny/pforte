#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Packs one release archive per architecture and writes SHA256SUMS. The same input gives the same
# bytes: owner, mode, order and time of the files are fixed. Needs GNU tar.
# Usage: dist.sh <version> <unix time> <binaries dir> <licences file> <output dir>
# Runs in the build container (make dist), in the root of the source.
set -eu

[ "$#" -eq 5 ] || { echo "dist: five arguments are needed" >&2; exit 2; }
version=${1#v} epoch=$2 binaries=$3 licenses=$4 output=$5

case $version in
    '' | *[!0-9A-Za-z.+_-]*) echo "dist: the version is not usable in a file name" >&2; exit 2 ;;
esac
case $epoch in
    '' | *[!0-9]*) echo "dist: the time is not a number" >&2; exit 2 ;;
esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$output"

for arch in arm64 amd64; do
    name="pforte_${version}_darwin_$arch"
    mkdir "$work/$name"
    for program in pforte pfortectl; do
        install -m 0755 "$binaries/$program-darwin-$arch" "$work/$name/$program"
    done
    install -m 0644 README.md LICENSE internal/helper/install/io.github.jc3rny.pforte.plist "$licenses" "$work/$name/"
    # Written by release-please with the first release.
    [ ! -f CHANGELOG.md ] || install -m 0644 CHANGELOG.md "$work/$name/"
    chmod 0755 "$work/$name"
    tar -C "$work" --format=ustar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$epoch" \
        -cf "$work/$name.tar" "$name"
    gzip -n -9 <"$work/$name.tar" >"$output/$name.tar.gz"
done
cd "$output"
sha256sum -- *.tar.gz >SHA256SUMS
cat SHA256SUMS
