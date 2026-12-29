# Brief: screen time for Linux

What the user asked for on 2026-12-29. This is the starting point for the plan; decisions go into
`design/` once they are made together.

## Goal

Screen time software for children's accounts that works reliably on any Linux, with KDE Plasma
sessions as the main target. The baseline is Microsoft Family Safety screen time on Windows:

- a time limit for the whole system, and limits for specific apps;
- console logins count too: a child must not get around the limits by logging in on a TTY (or
  over SSH);
- remote control from the parent, which the AUR tool the user tried lacks.

## Remote control, in steps

1. A small web interface first, through which a parent can unlock time or apps.
2. Later a server component the parent controls, and a small phone app with push notifications,
   like Google Family Link: the child asks for more time or an app on the device, the parent gets
   a push and confirms it on the phone.

## What already exists in this repo

- The Go template (`gentoomaniac/go-template`: Kong CLI, zerolog, goreleaser, GitHub workflows),
  committed on 2026-02-26.
- Uncommitted experiment by the user in `cmd/agent/main.go`: lists the sessions on `seat0` over
  logind D-Bus (user, start time, active, locked). Note that seat0 only lists seat sessions:
  SSH sessions have no seat, so `Manager.ListSessions` is the complete list.
- Uncommitted `script.sh`: lists the non-minimised windows' resource classes through a KWin
  script over D-Bus.

Leave these uncommitted until the user says what to do with them.

## Starting notes (not decisions)

Ideas to weigh in the planning, each to be checked before it is relied on:

- Logins: a PAM account module in the shared stack denies a login when no time is left, which
  covers SDDM, TTY and SSH alike. Gentoo and Arch PAM stacks differ.
- Running sessions: logind can lock (`LockSession`) and end (`TerminateSession`) them, and its
  session list sees every login.
- Apps on KDE: Plasma starts apps in systemd scopes (`app-<desktop id>-<n>.scope`) under the
  user's `user@.service`, so a root daemon can tell apps apart by cgroup and stop or freeze one.
  The KWin script shows which window is in front. Outside KDE: process names from `/proc`.
- Tamper resistance: the daemon runs as root and the child account has no admin rights; time
  counting must survive clock changes and reboots.
- Push without a phone app of our own at first: a self-hosted ntfy server could carry the
  requests.
