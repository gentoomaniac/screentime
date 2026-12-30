#!/bin/sh
# Packs the Plasma applet, without its tests, into <outdir>/screentime-applet_<version>.plasmoid.
# A .plasmoid is a zip with metadata.json at its root, as kpackagetool6 -i expects it.
# Usage: release-applet.sh <version> <outdir>
set -eu

version=$1
outdir=$(mkdir -p "$2" && cd "$2" && pwd)

cd "$(dirname "$0")/../applet"
rm -f "$outdir/screentime-applet_$version.plasmoid"
zip -qr -X "$outdir/screentime-applet_$version.plasmoid" metadata.json contents
