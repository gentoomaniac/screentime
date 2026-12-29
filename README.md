# screentime

Screen time limits for children's Linux accounts, with a budget shared across all computers of a
household and a web page for the parents. Modelled on Microsoft Family Safety screen time; KDE
Plasma is the main desktop, Gentoo and Arch with systemd the targets.

Work in progress: the design is in [design/](design/overview.md), the open work in
[TASKS.md](TASKS.md).

## Programs

- `screentime-server`: runs on one always-on machine at home. Stores the children, computers
  and rules, serves the parents' web page and answers the clients.
- `screentime-client`: runs as a root service on each computer. Counts the time of the linked
  accounts, warns, locks and logs out, and checks logins through PAM.

Both are empty shells for now.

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
