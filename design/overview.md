# Overview

Decided with the user on 2026-12-29. One file per topic in `design/`; this one ties them together.

## What v1 does

Screen time limits for children's Linux accounts on the computers of one household, with a
budget shared across all computers and a web page for the parents.

- A **server** on the home server: SQLite, plain HTML pages for the parents, and the Connect API
  the clients poll ([server.md](server.md), [protocol.md](protocol.md)).
- A **client** on each computer, a root systemd service: watches the sessions over logind, counts
  the time, warns, locks and logs out, and answers the login check ([client.md](client.md)).
- A **login check** in PAM that asks the local client, so desktop, TTY and SSH logins are all
  covered, also while the server is down.
- Rules: a daily budget per weekday, time windows that allow use, time windows that deny use
  ([rules.md](rules.md)).

## Targets

Gentoo and Arch, systemd only. KDE Plasma is the main desktop; anything that is specific to a
desktop (notifications) is done for KDE first. Static computers at home; the design still works
when one is offline for a while.

## Model

- **Child:** an account on the server, with rules, a budget reset time and a budget per weekday.
- **Computer:** added on the web page, which gives a token and the server's certificate
  fingerprint for the client's config.
- **Login:** a link from a child to a user ID on one computer. Each login either counts toward
  the child's shared budget or has a budget of its own.

## Installing

Systemd units, the `screentime-server` user and the `screentime` group, example configs and the
Arch and Gentoo packages are in `packaging/`; the steps are in [docs/install.md](../docs/install.md).

## The user's experiment

`cmd/agent/main.go` (uncommitted) is dropped: a broken copy-paste that only lists seat sessions.
`script.sh` (the KWin window list) is kept as a note for limits per app, if they ever come
([later.md](later.md)). Neither is changed until a task does it with the user's go.

## Deliberately left out of v1

See [later.md](later.md): limits per app, separate parent accounts, push and a phone app, a
panel widget, OpenRC, idle detection beyond the lock screen.
