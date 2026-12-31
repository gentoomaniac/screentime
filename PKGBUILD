# Maintainer: Marco Siebecke <marco@siebecke.se>
#
# The client for a child's computer, from the release binaries. The homelab pacman repo builds this
# file; packaging/arch/PKGBUILD builds client and server from source.
# On a release: set pkgver, then run updpkgsums.
pkgname=screentime-client
pkgver=0.3.0
pkgrel=1
pkgdesc="Screen time limits for children's Linux accounts (client)"
arch=('x86_64' 'aarch64')
url="https://github.com/gentoomaniac/screentime"
license=('MIT')
depends=('systemd' 'pam' 'util-linux')
optdepends=('sudo: lets the client show which children have admin rights'
            'plasma-workspace: the Screen Time panel applet (also plasma5support)')
conflicts=('screentime')
options=('!debug' '!strip')

_release="${url}/releases/download/v${pkgver}"
source=("${_release}/screentime-extras_${pkgver}.tar.gz"
        "${_release}/screentime-applet_${pkgver}.plasmoid"
        "LICENSE-${pkgver}::https://raw.githubusercontent.com/gentoomaniac/screentime/v${pkgver}/LICENSE")
noextract=("screentime-applet_${pkgver}.plasmoid")
source_x86_64=("${_release}/${pkgname}_${pkgver}_linux-amd64")
source_aarch64=("${_release}/${pkgname}_${pkgver}_linux-arm64")
sha256sums=('a8e7ce4ff668d41ee4b41106b3122567732a6c7c486290a5ea7c26d4e563ecdc'
            '30cb37520ba410ef83380e14ed783d09e70a7d11811273a4a0e9ec3a064b5109'
            '1e05d69286fba15c2b04d6d87539e1ed1540e881e3691b6c911140b0b2d344c4')
sha256sums_x86_64=('0866ca69b7697d693d1d6c27552197df3c2ecb51b00a6a793c5773299441d472')
sha256sums_aarch64=('f5b731d2dbed21e0dfd9e464d39768a958fa8658d1cb5ef1c746ca6151c998cd')

package() {
  local goarch=amd64
  [ "$CARCH" = aarch64 ] && goarch=arm64
  install -Dm755 "${pkgname}_${pkgver}_linux-${goarch}" "$pkgdir/usr/bin/$pkgname"

  local extras="screentime-extras_${pkgver}"
  install -Dm644 -t "$pkgdir/usr/lib/systemd/system" "$extras/systemd/$pkgname.service"
  # Only the group: the server's user in screentime.sysusers is not needed here.
  install -dm755 "$pkgdir/usr/lib/sysusers.d"
  grep '^g screentime ' "$extras/systemd/screentime.sysusers" > "$pkgdir/usr/lib/sysusers.d/$pkgname.conf"
  chmod 644 "$pkgdir/usr/lib/sysusers.d/$pkgname.conf"

  local plasmoid="$pkgdir/usr/share/plasma/plasmoids/net.gentoomaniac.screentime"
  install -dm755 "$plasmoid"
  bsdtar -xf "screentime-applet_${pkgver}.plasmoid" --no-same-owner --no-same-permissions -C "$plasmoid"
  chmod -R u=rwX,go=rX "$plasmoid"
  install -Dm644 "$extras/logo-framed.svg" "$pkgdir/usr/share/icons/hicolor/scalable/apps/screentime.svg"

  install -Dm644 -t "$pkgdir/usr/share/doc/$pkgname" "$extras"/{README,install,pam}.md
  install -Dm644 -t "$pkgdir/usr/share/doc/$pkgname/examples" "$extras/examples/client.toml"
  install -Dm644 "LICENSE-${pkgver}" "$pkgdir/usr/share/licenses/$pkgname/LICENSE"
}
