# Copyright 2026 Marco Siebecke
# Distributed under the terms of the GNU General Public License v2

EAPI=8

inherit go-module systemd xdg

DESCRIPTION="Screen time limits for children's Linux accounts, shared across computers"
HOMEPAGE="https://github.com/gentoomaniac/screentime"
SRC_URI="https://github.com/gentoomaniac/screentime/archive/refs/tags/v${PV}.tar.gz -> ${P}.tar.gz"
# Dependency tarball of the Go modules, as go-module.eclass describes it (the current practice
# for packages without a vendor directory; EGO_SUM is gone). Made and attached to the release by
# hand until a release workflow does it:
#   GOMODCACHE="${PWD}"/go-mod go mod download -modcacherw
#   XZ_OPT='-T0 -9' tar -acf screentime-${PV}-deps.tar.xz go-mod
SRC_URI+=" https://github.com/gentoomaniac/screentime/releases/download/v${PV}/${P}-deps.tar.xz"

# The project's own license (MIT, as in .goreleaser.yaml) and those of the Go modules in go.mod,
# taken from their repositories by hand: check with dev-go/lichen when the release is made.
LICENSE="MIT"
LICENSE+=" Apache-2.0 BSD BSD-2"
SLOT="0"
KEYWORDS="~amd64 ~arm64"

# The client needs util-linux for runuser; sudo only for the admin hint on the web page.
DEPEND="
	acct-group/screentime
	acct-group/screentime-server
	acct-user/screentime-server
"
RDEPEND="
	${DEPEND}
	sys-apps/systemd
	sys-apps/util-linux
	sys-libs/pam
"
BDEPEND=">=dev-lang/go-1.27"

# The project runs its tests in its own CI.
RESTRICT="test"

src_compile() {
	local ldflags="-X main.version=${PV} -X main.commit=v${PV} -X main.builtBy=portage"
	local bin
	for bin in screentime-server screentime-client; do
		CGO_ENABLED=0 ego build -trimpath -buildmode=pie \
			-ldflags "${ldflags} -X main.binName=${bin}" \
			-o "bin/${bin}" "./cmd/${bin}" || die
	done
}

src_install() {
	dobin bin/screentime-server bin/screentime-client

	systemd_dounit packaging/systemd/screentime-server.service packaging/systemd/screentime-client.service

	# The Plasma applet: the package files only, not its tests.
	insinto /usr/share/plasma/plasmoids/net.gentoomaniac.screentime
	doins applet/metadata.json
	doins -r applet/contents
	newicon -s scalable assets/logo/logo-framed.svg screentime.svg

	dodoc README.md docs/install.md docs/pam.md
	# Not compressed, so they can be copied as they are.
	docinto examples
	dodoc packaging/examples/*
	docompress -x "/usr/share/doc/${PF}/examples"
}

pkg_postinst() {
	xdg_pkg_postinst
	elog "The Screen Time panel applet needs kde-plasma/plasma-workspace; add it with \"Add Widgets\"."
	elog "Set up the server and the client as ${EROOT}/usr/share/doc/${PF}/install.md says."
	elog "The PAM login check is a manual step: read ${EROOT}/usr/share/doc/${PF}/pam.md*"
	elog "(it is compressed) before editing /etc/pam.d, and take the PAM lines out BEFORE you unmerge this"
	elog "package: with the binary gone, the check fails and the children can't log in."
}

pkg_postrm() {
	xdg_pkg_postrm
}
