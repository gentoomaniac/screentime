#!/bin/sh
# Packs what the binaries need around them (units, sysusers, examples, docs, logo) into
# <outdir>/screentime-extras_<version>.tar.gz, for installs that are not a distribution package.
# Usage: release-extras.sh <version> <outdir>
set -eu

version=$1
outdir=$(mkdir -p "$2" && cd "$2" && pwd)
name=screentime-extras_$version

cd "$(dirname "$0")/.."
stage=$(mktemp -d "${TMPDIR:-${XDG_CACHE_HOME:-$HOME/.cache}}/screentime-extras.XXXXXX")
trap 'rm -rf "$stage"' EXIT

mkdir -p "$stage/$name"
cp -r packaging/systemd packaging/examples "$stage/$name/"
cp README.md docs/install.md docs/client-setup.md docs/pam.md "$stage/$name/"
cp assets/logo/*.svg "$stage/$name/"

tar -C "$stage" --sort=name --owner=0 --group=0 --numeric-owner -czf "$outdir/$name.tar.gz" "$name"
