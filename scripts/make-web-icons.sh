#!/bin/sh
# Renders the web app icons from the logo (needs rsvg-convert); run it when the logo changes and
# commit the PNGs. The "any" icons keep the rounded frame. The maskable one and the iOS
# home-screen icon are full-bleed squares, as the platforms cut their own shape; the mark sits
# inside the maskable safe zone already.
set -eu
cd "$(dirname "$0")/.."
logo=assets/logo/logo-framed.svg
out=pkg/server/static
work=${TMPDIR:-$HOME/.cache/screentime-work/tmp}
mkdir -p "$work"
full_bleed=$(mktemp "$work/screentime-icon.XXXXXX")
trap 'rm -f "$full_bleed"' EXIT

sed 's/x="16" y="16" width="480" height="480" rx="112"/x="0" y="0" width="512" height="512" rx="0"/' "$logo" >"$full_bleed"

rsvg-convert -w 192 -h 192 "$logo" -o "$out/icon-192.png"
rsvg-convert -w 512 -h 512 "$logo" -o "$out/icon-512.png"
rsvg-convert -w 512 -h 512 "$full_bleed" -o "$out/icon-maskable-512.png"
rsvg-convert -w 180 -h 180 "$full_bleed" -o "$out/apple-touch-icon.png"
