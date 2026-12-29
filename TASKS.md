# Tasks

Open tasks, new ones at the end. Each task keeps the same fields so it can move to a Lanes board
one to one later:

- **Status:** open, in progress, in review, done. Changes only together with a History line.
- **Created / Started / Done:** date and time (CET) of the change.
- **Depends on:** tasks that must be merged first.
- **History:** one line per change, newest last: what changed and who (user, coordinator, worker).
- **Brief:** what a `my-developer` worker needs. The design in `design/` is part of every brief.

A merged task moves with its full text to `docs/tasks-done.md` in its last commit.

Every brief also holds: scratch and temp files under `~/.cache/screentime-work/<task>/`, and Go
commands run with `TMPDIR=~/.cache/screentime-work/tmp`; never `/tmp`. Focused, strict unit
tests of the changed code, each seen failing once. Atomic commits.

---

## T1 Clean up the repo and set up two programs

- **Status:** in progress
- **Created:** 2026-12-29 21:43
- **Started:** 2026-12-29 21:55
- **Done:** –
- **Depends on:** –
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).
  - 2026-12-29 21:55: started; small enough for the coordinator to do itself, then a Sonnet
    review (coordinator).

### Brief

The repo holds the Go template (Kong CLI, zerolog, goreleaser, GitHub workflows) and an
uncommitted experiment of the user's. The user agreed on 2026-12-29 to drop the experiment in
`cmd/agent/main.go` and to keep `script.sh` as a note.

- Restore `cmd/agent/main.go`, `go.mod`, `go.sum` to the committed state (dropping the
  experiment), then remove `cmd/agent` and the placeholder `pkg/screentime`.
- Move `script.sh` to `docs/notes/kwin-window-list.sh` with a two-line comment on what it shows.
- Add `cmd/screentime-server` and `cmd/screentime-client`, each a Kong CLI with the template's
  logging and `--version`, doing nothing else yet.
- Update `.goreleaser.yaml`, the workflows and `README.md` for the two binaries.
- Done when: both build, `go vet` and the existing tests pass, `--version` works on both.

## T2 API definition with Connect

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T1
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

Define the client–server protocol of `design/protocol.md` in protobuf, served with Connect
(connectrpc.com/connect).

- `proto/screentime/v1/client.proto`: one `Poll` RPC. Request: per login (user ID on this
  computer) the budget day, total minutes used on it, and whether the user has admin rights.
  Answer: per login the minutes left, today's allowed and denied windows, warning times, grace
  period, and pending commands (lock now, log out now). The computer is identified by its token
  in an `Authorization: Bearer` header, not in the message.
- Code generation with `buf` (`buf.yaml`, `buf.gen.yaml`), generated code committed under
  `pkg/api/`, and a `go generate` line or Make target that runs it.
- Comments on every message and field: what it means, units (minutes), time zone (server's).
- Done when: the generated code builds, and a tiny test starts a Connect handler with a stub and
  calls it from a Connect client.

## T3 Rules engine

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T1
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

A pure Go package `pkg/rules` implementing `design/rules.md`, with no network, database or
clock of its own (time is passed in).

- Input: a child's budget per weekday, reset time, allowed and denied windows per weekday, extra
  minutes for the current budget day, minutes used, and the current time in the server's zone.
- Output: the budget day the time falls in, whether use is allowed now, minutes left, and the
  time when that answer next changes (window opens or closes, budget runs out at this rate).
- Rules: allowed windows add up; no allowed window on a day means open all day; any denied
  window wins; budget must be left. Windows don't cross midnight.
- Budget day runs from reset time to reset time and takes the budget of the weekday it starts on.
- Table tests for: reset at 00:00 and at 04:00 (play 23:00–01:00 counts to the evening), deny
  inside allow, two allow windows, empty day, budget used up inside a window, extra minutes, DST
  changes in Europe/Stockholm.
- Done when: tests pass and cover each rule in `design/rules.md`.

## T4 Server: storage and poll handler

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T2, T3
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

The server side of `design/server.md` and `design/protocol.md`, without the web page.

- SQLite (pure Go driver, e.g. `modernc.org/sqlite`, so no cgo) with tables for children (budget
  per weekday, reset time, windows), computers (name, token hash), logins (child, computer, user
  ID, shared or own budget), usage (login, budget day, total minutes, admin flag, last seen),
  extra minutes, and pending commands. Schema migrations in code, versioned.
- The `Poll` handler: check the token, store the reported totals (keep the larger total per login
  and budget day, so repeats and old reports change nothing), sum the shared logins per child,
  answer through `pkg/rules`, hand out and clear pending commands.
- TLS: on first start make a self-signed certificate and key in the data dir and log its
  SHA-256 fingerprint; use a configured certificate and key instead when given.
- Config via the Kong CLI: listen address, data dir, optional cert and key.
- A small `screentime-server` subcommand to add a computer from the shell (prints token and
  fingerprint), until the web page exists.
- Done when: unit tests cover the handler with an in-memory database, and a curl call against a
  running server returns an answer.

## T5 Server: web page

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T4
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

The parents' web page of `design/server.md`: server-rendered HTML (`html/template`, embedded),
no JavaScript framework, usable on a phone.

- Login with one master password (hash in config or data dir), a session cookie, rate limiting
  on failed logins.
- Pages: overview (each child's time used and left, computers in use now, admin-rights warning),
  child (budget per weekday, reset time, allowed and denied windows, add minutes for today, lock
  now / log out now), computers (add: shows token and certificate fingerprint once; link logins
  to children; shared or own budget).
- CSRF protection on every form.
- Done when: handler tests cover login, each form and its effect on the database.

## T6 Client: sessions and counting

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T1, T3
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

The first part of `design/client.md`.

- Read all sessions from logind over the system D-Bus (`Manager.ListSessions`, not seat0 only)
  with user ID, type, and `LockedHint`; follow changes through logind's signals, with a periodic
  re-read as fallback. Use `github.com/godbus/dbus/v5`.
- Count unlocked time per user ID and budget day (budget day from `pkg/rules`, with the last known
  reset time). Count with the monotonic clock, so a changed wall clock doesn't add or remove time.
- Save the counts to a root-only state file in `/var/lib/screentime/`, written atomically, often
  enough that a crash loses at most a minute.
- logind behind a small interface so the tests use a fake (strict: unexpected calls fail).
- Done when: unit tests cover lock/unlock, two sessions of one user, budget day change, restart
  from the state file, and a wall-clock jump.

## T7 Client: polling and offline

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T2, T6
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

- Poll the server every 30 seconds as in `design/protocol.md`: totals per login, admin flag from
  `sudo -l -U <user>` (cached, refreshed every few minutes).
- TLS: trust the server by the SHA-256 fingerprint in the config, or by the system CAs when no
  fingerprint is set.
- Keep the last answer in the state file. Offline, count down from it and apply its windows.
- Config file `/etc/screentime/client.toml` (or the format the template prefers): server URL,
  token, fingerprint.
- Done when: tests with a fake server cover a normal poll, a lost answer, an outage and the
  report after it, a wrong fingerprint (refused).

## T8 Client: enforcement

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T7
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

- Warnings at the configured minutes left (from the server's answer): a desktop notification in
  the user's KDE session (`org.freedesktop.Notifications` on the user's session bus), and a
  `wall`-style message to TTY and SSH sessions of that user.
- When no time is left or a window closes: `LockSession`, then `TerminateSession` after the grace
  period if still out of time. Same for the commands lock now and log out now.
- Unlocking within the grace period without new time locks again at once.
- Done when: tests with the fake logind and a fake notifier cover each step and the commands.

## T9 Login check in PAM

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T6
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).

### Brief

- The client listens on a root-only Unix socket in `/run/screentime/`. `screentime-client check
  <user>` asks it whether the user may log in now and exits 0 or 1.
- Hook it into PAM with `pam_exec` as an account check; users that are not linked to a child
  always pass. If the client is not running, decide from the state file (fail closed for linked
  users, open for all others).
- Document the PAM lines for Gentoo and Arch (SDDM, login, sshd), and check them on both.
- Done when: unit tests cover the socket protocol and the fallback, and the docs name the files.

## T10 Installing

- **Status:** open
- **Created:** 2026-12-29 21:43
- **Started:** –
- **Done:** –
- **Depends on:** T5, T8, T9
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).
  - 2026-12-29 21:55: Arch PKGBUILD and Gentoo ebuild added to the scope (user).

### Brief

- systemd units for server and client (hardened: `ProtectSystem`, `StateDirectory`, and so on,
  as far as D-Bus and logind allow).
- An install guide in `docs/install.md`: server setup, adding a computer, client config, PAM,
  the self-signed or own certificate, and a note that access from outside needs the user's own
  reverse proxy with TLS or a VPN.
- Packages: an Arch `PKGBUILD` in `dist/arch/` and a Gentoo ebuild in `dist/gentoo/`
  (`app-admin/screentime`), both building from a release tag and installing the binaries, the
  systemd units and example configs. Check that each builds on its distribution.
