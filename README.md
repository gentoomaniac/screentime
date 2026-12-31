<p align="center">
  <img src="assets/logo/banner.svg" alt="screentime: screen time limits for Linux families" width="100%">
</p>

<p align="center">
  <a href="https://github.com/gentoomaniac/screentime/actions/workflows/tests.yaml"><img src="https://github.com/gentoomaniac/screentime/actions/workflows/tests.yaml/badge.svg?branch=main" alt="Tests"></a>
  <a href="https://github.com/gentoomaniac/screentime/actions/workflows/releases.yaml"><img src="https://github.com/gentoomaniac/screentime/actions/workflows/releases.yaml/badge.svg" alt="Release build"></a>
  <a href="https://github.com/gentoomaniac/screentime/releases/latest"><img src="https://img.shields.io/github/v/release/gentoomaniac/screentime?include_prereleases&sort=semver" alt="Latest release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/gentoomaniac/screentime" alt="Go version"></a>
  <a href="https://goreportcard.com/report/github.com/gentoomaniac/screentime"><img src="https://goreportcard.com/badge/github.com/gentoomaniac/screentime" alt="Go Report Card"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/gentoomaniac/screentime" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/platform-Linux%20%7C%20systemd-1f5fb8" alt="Platform: Linux with systemd">
</p>

Screen time limits for children's Linux accounts, with a budget shared across all computers of a
household and a web page for the parents. Modelled on Microsoft Family Safety screen time. It
works on the system level, through logind sessions and PAM, so any desktop, the text console and
SSH are covered; KDE Plasma gets a panel applet and desktop notifications. Gentoo and Arch with
systemd are the targets.

Work in progress: the design is in [design/](design/overview.md).

## Programs

- `screentime-server`: runs on one always-on machine at home. Stores the children, computers
  and rules, serves the parents' web page and answers the clients.
- `screentime-client`: runs as a root service on each computer. Counts the time of the linked
  accounts, warns, locks and logs out, and checks logins through PAM.
- `applet/`: a Plasma 6 panel applet that shows the child the time left, the week's rules, and
  lets them ask for more time.

## Installing

See [docs/install.md](docs/install.md); the PAM login check is in [docs/pam.md](docs/pam.md).
For a child's computer, the short version is [docs/client-setup.md](docs/client-setup.md).
Packages for Arch and Gentoo are in [packaging/](packaging/). The server is also a Docker image,
`ghcr.io/gentoomaniac/screentime-server`: see [Server as a Docker container](docs/install.md#server-as-a-docker-container).

## Building

```
go build ./cmd/...
```

or, for release-style binaries with version information:

```
goreleaser build --snapshot --clean
```

## Releases

Tag `vX.Y.Z` and push the tag. The release workflow runs the tests (`.github/workflows/tests.yaml`)
and then goreleaser, which attaches to the GitHub release:

- the `screentime-server` and `screentime-client` binaries for linux amd64 and arm64, as plain
  files, as `.tar.gz` and as `.deb`;
- `screentime-applet_X.Y.Z.plasmoid`: the Plasma applet, for `kpackagetool6 -t Plasma/Applet -i`;
- `screentime-extras_X.Y.Z.tar.gz`: the systemd units, sysusers file, examples, docs and logo;
- `screentime-X.Y.Z-deps.tar.xz`: the Go modules, which the Gentoo ebuild fetches;
- `sha256sums.txt` for all of them.

The Arch and Gentoo packages build from the source tarball GitHub makes for the tag. After
tagging, run `updpkgsums` for the PKGBUILD and `ebuild ... manifest` for the ebuild.

Built from [gentoomaniac/go-template](https://github.com/gentoomaniac/go-template): Kong CLI,
zerolog, goreleaser and GitHub workflows.
