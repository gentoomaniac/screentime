# Client

Decided with the user on 2026-12-29.

A Go program running as a root systemd service on each computer.

- **Sessions:** all sessions from logind (`Manager.ListSessions`, not only seat0, so SSH is
  included), with user, type and `LockedHint`. Locks with `LockSession`, logs out with
  `TerminateSession`.
- **Counting:** unlocked time per login and budget day, saved to local state so a reboot or an
  outage loses nothing. Time counting must not be fooled by a changed clock.
- **Polling:** reports and fetches the state as in [protocol.md](protocol.md).
- **Warnings:** a KDE desktop notification in the user's session; a `wall`-style message on TTY
  and SSH sessions.
- **Login check:** a PAM hook (e.g. `pam_exec` calling the client binary) asks the running
  client over a local socket whether the user may log in. It works from local state, so logins
  are checked while the server is down. Gentoo and Arch PAM stacks differ; both get documented.
- **Config:** server address, computer token, and the server certificate's fingerprint unless
  the server has a certificate signed by a CA.

## Counting and local state

Decided with the user on 2026-12-29 (T6).

- **Which time counts:** per uid, a second counts if the uid has at least one session of class
  `user` that is either on a seat, `Active` (in front) and not `LockedHint`, or without a seat
  (SSH, remote) and present. A background session on another VT does not count, so a sibling's
  session is not charged. Several sessions of one uid on one computer count once. All uids with
  sessions are counted and later reported; the server ignores unlinked ones.
- **Clock:** a tick (default 5 s) adds the monotonic time since the last one, so a changed wall
  clock adds or removes nothing. A gap above twice the tick (a stall; the monotonic clock
  does not run during suspend) counts one tick.
  Session changes (logind signals, plus a full re-read every 30 s) first count the time up to
  the change. If logind cannot be read, the last known sessions stay in force, so counting goes
  on (each failure is logged as an error): a broken logind must not stop the count. A session
  with unreadable properties is skipped with a warning. Only the budget day comes from the wall
  clock.
- **Budget day:** from `pkg/rules` with the user's last known reset minute and time zone, 00:00
  in the local zone until the server has told them, and also if the known rules are rejected
  (warning logged): counting never stops. A tick belongs to the budget day it ends in, so a
  boundary can be off by one tick.
- **State file:** JSON, `/var/lib/screentime/state.json` (`--state-file`), directory 0700, file
  0600, replaced atomically, written every 30 s and on shutdown. It holds the format version and,
  per uid, the rules slot (reset minute, time zone) and the used seconds per budget day, the
  current budget day and the one before it (days after it stay, so a clock set back loses
  nothing). A corrupt file is moved to `state.json.corrupt-<time>` by `run`, which then starts
  empty. The directory must be owned by the client's user and is narrowed to 0700.
- **CLI:** `screentime-client run` watches and counts until SIGTERM or SIGINT; `status` prints
  the state file as uid, budget day and minutes (seconds / 60, rounded down); it changes nothing
  and reports a corrupt file as an error.
