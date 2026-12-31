# Maintainer: Marco Siebecke <marco@siebecke.se>
#
# The client for a child's computer, from the release binaries. The homelab pacman repo builds this
# file; packaging/arch/PKGBUILD builds client and server from source.
# On a release: set pkgver, then run updpkgsums.
pkgname=screentime-client
pkgver=0.4.0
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
sha256sums=('3c672e33b8bc860c5936df37adcf91e0e13051c6189757e44beac925246629e7'
            '84ee149d80b6db0b4adaa20f2c0870a5e440de4dd9364b21d676632047934e5d'
            '1e05d69286fba15c2b04d6d87539e1ed1540e881e3691b6c911140b0b2d344c4')
sha256sums_x86_64=('21c18b3e2be47038951fb3b8e999c2bc2b04812ddcfe7a468e5fd27277853c73')
sha256sums_aarch64=('6d080d01db6d2f7c9a041489d7edd06975c80c1a663657a91b962a01bbe7b48b')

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

  install -Dm644 -t "$pkgdir/usr/share/doc/$pkgname" "$extras"/{README,client-setup,install,pam}.md
  install -Dm644 -t "$pkgdir/usr/share/doc/$pkgname/examples" "$extras/examples/client.toml"
  install -Dm644 "LICENSE-${pkgver}" "$pkgdir/usr/share/licenses/$pkgname/LICENSE"
}
