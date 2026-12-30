<p align="center">
  <img src="assets/logo/logo-framed.svg" alt="screentime logo" width="128" height="128">
</p>

<h1 align="center">screentime</h1>

<p align="center">
  <a href="https://github.com/gentoomaniac/screentime/actions/workflows/tests.yaml"><img src="https://github.com/gentoomaniac/screentime/actions/workflows/tests.yaml/badge.svg?branch=main" alt="Tests"></a>
  <a href="https://github.com/gentoomaniac/screentime/actions/workflows/releases.yaml"><img src="https://github.com/gentoomaniac/screentime/actions/workflows/releases.yaml/badge.svg" alt="Release build"></a>
  <a href="https://github.com/gentoomaniac/screentime/releases/latest"><img src="https://img.shields.io/github/v/release/gentoomaniac/screentime?include_prereleases&sort=semver" alt="Latest release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/gentoomaniac/screentime" alt="Go version"></a>
  <a href="https://goreportcard.com/report/github.com/gentoomaniac/screentime"><img src="https://goreportcard.com/badge/github.com/gentoomaniac/screentime" alt="Go Report Card"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/gentoomaniac/screentime" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/platform-Linux%20%7C%20KDE%20Plasma%206-1f5fb8" alt="Platform: Linux, KDE Plasma 6">
</p>

Screen time limits for children's Linux accounts, with a budget shared across all computers of a
household and a web page for the parents. Modelled on Microsoft Family Safety screen time; KDE
Plasma is the main desktop, Gentoo and Arch with systemd the targets.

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
Packages for Arch and Gentoo are in [packaging/](packaging/).

## Building

```
go build ./cmd/...
```

or, for release-style binaries with version information:

```
goreleaser build --snapshot --clean
```

Built from [gentoomaniac/go-template](https://github.com/gentoomaniac/go-template): Kong CLI,
zerolog, goreleaser and GitHub workflows.
