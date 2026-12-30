#!/bin/sh
# Vendors what the parents' web page styles itself with into pkg/server/static, so nothing loads
# from outside at run time:
#
#   - Beer CSS (MIT), the Material 3 component CSS, into vendor/beercss-<version>/. Its
#     @font-face rules are dropped: they point at a CDN and at the 450 KB icon font, and the page
#     draws its icons from icons.svg instead. Only the CSS is used, not Beer CSS's JavaScript. The
#     relative url(shape.svg) masks of its shape classes are not shipped: the page uses none.
#   - icons.svg, a sprite of the few Material icons the page uses (Apache 2.0, from the npm package
#     @material-design-icons/svg); the licence goes next to it as icons.LICENSE.txt.
#
# To update: raise a version below (pick one at least two weeks old), run this, look at the diff,
# check the pages, and update the version in pkg/server/templates/layout.html. To use another icon,
# add its name to ICONS (see outlined/ in the icon package); "id=file" gives an icon another
# name than its file.
set -eu
cd "$(dirname "$0")/.."

BEERCSS_VERSION=5.0.3
ICONS_VERSION=0.14.15
# blocked-clock: Material has no clock with a block sign; a struck-through hourglass says "time is not available".
ICONS="home computer settings add content_copy close keyboard_arrow_up keyboard_arrow_down person_add schedule lock_open logout warning check_circle notifications more_vert blocked-clock=hourglass_disabled"

static=pkg/server/static
work=${TMPDIR:-$HOME/.cache/screentime-work/tmp}/vendor-web-assets
rm -rf "$work"
mkdir -p "$work/beercss" "$work/icons"
trap 'rm -rf "$work"' EXIT

npm pack "beercss@$BEERCSS_VERSION" --pack-destination "$work/beercss" --silent >/dev/null
tar xzf "$work/beercss/beercss-$BEERCSS_VERSION.tgz" -C "$work/beercss"
vendor=$static/vendor/beercss-$BEERCSS_VERSION
rm -rf "$static"/vendor/beercss-*
mkdir -p "$vendor"
perl -0pe 's/\@font-face\{[^}]*\}//g' "$work/beercss/package/dist/cdn/beer.min.css" >"$vendor/beer.min.css"
cp "$work/beercss/package/LICENSE" "$vendor/LICENSE.txt"
if grep -q 'https\?://' "$vendor/beer.min.css"; then
	echo "beer.min.css still names an outside address" >&2
	exit 1
fi

npm pack "@material-design-icons/svg@$ICONS_VERSION" --pack-destination "$work/icons" --silent >/dev/null
tar xzf "$work/icons"/material-design-icons-svg-*.tgz -C "$work/icons"
{
	printf '<svg xmlns="http://www.w3.org/2000/svg">\n'
	for icon in $ICONS; do
		name=${icon%%=*}
		file=${icon#*=}
		# The icon files are <svg ... viewBox="0 0 24 24"><path .../></svg>; keep the path as a symbol.
		sed -e "s|^<svg [^>]*>|<symbol id=\"$name\" viewBox=\"0 0 24 24\">|" -e 's|</svg>|</symbol>|' "$work/icons/package/outlined/$file.svg"
		echo
	done
	printf '</svg>\n'
} >"$static/icons.svg"
cp "$work/icons/package/LICENSE" "$static/icons.LICENSE.txt"
