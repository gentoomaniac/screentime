#!/bin/sh
# Packs the Go module cache into <outdir>/screentime-<version>-deps.tar.xz, the dependency
# tarball the Gentoo ebuild fetches (go-module.eclass: a go-mod directory, unpacked into the
# build's module cache).
# Usage: release-deps.sh <version> <outdir>
set -eu

version=$1
outdir=$(mkdir -p "$2" && cd "$2" && pwd)

cd "$(dirname "$0")/.."
stage=$(mktemp -d "${TMPDIR:-${XDG_CACHE_HOME:-$HOME/.cache}}/screentime-deps.XXXXXX")
trap 'chmod -R u+w "$stage"; rm -rf "$stage"' EXIT

GOMODCACHE="$stage/go-mod" go mod download -modcacherw
XZ_OPT='-T0 -9' tar -C "$stage" --sort=name --owner=0 --group=0 --numeric-owner \
	-cJf "$outdir/screentime-$version-deps.tar.xz" go-mod
