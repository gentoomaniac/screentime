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
- **Config:** see "Polling and the stored answer" below.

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
  per uid whether it is managed, allowed and how many minutes are left, then the counted budget
  days and minutes (seconds / 60, rounded down); it changes nothing and reports a corrupt file as
  an error.

## Polling and the stored answer

Decided with the user on 2026-12-29 (T7).

- **Config:** `/etc/screentime/client.toml` (`--config`), TOML: `server` (an `https://` URL, e.g.
  `https://server:8443`; plain http is refused so the token never travels in clear, and redirects
  are not followed), `token`, `fingerprint` (optional) and `poll_interval` (default 30s).
  Unknown keys are an error. The file holds the token: root-owned 0600 or 0640; the client warns
  if others can read it. No config file means `run` counts from local state only and logs that it
  does not poll; an unusable one is logged as an error and treated the same, because counting
  must not stop.
- **TLS:** with a `fingerprint` (SHA-256 of the certificate's DER, hex with colons, as the server
  prints it) the leaf certificate must match it, compared in constant time; then the chain and
  name check are skipped, and only then. A wrong fingerprint is an error, never a fallback to the
  system CAs. Without a fingerprint the system CAs decide.
- **What is reported:** every poll (Connect, `Authorization: Bearer <token>`, 10 s timeout) sends,
  for every uid with counted time and every budget day kept in the state (current and previous,
  so a day's final total arrives after an offline rollover), the used minutes (seconds / 60,
  rounded down) and the admin flag. The admin flag is `sudo -n -l -U <user>` run as root: true if
  it lists commands the user may run, cached per uid for 5 minutes; a missing sudo, a timeout (5 s)
  or an unknown account means false.
- **The stored answer:** per uid the whole rule set (as plain Go types, not protobuf), warning and
  grace minutes, minutes left, the budget day it is for, the server time, and the seconds the
  client had counted on that budget day when it made the request (what the server's minutes left
  are based on, not what came in during the call). The time zone goes into the
  uid's rules slot, replacing the defaults. An answer that does not validate
  (`rules.RuleSet.Validate`) is logged and the old one stays. A uid the answer lacks is
  unmanaged (no limits) until an answer names it again; so is a uid never named. A failed poll
  changes nothing and is logged as a warning only when an outage starts (debug while it goes on,
  info on recovery). Pending commands are queued in memory for the enforcer, not saved.
- **Offline status** (`State.Status`, also behind `status`): on the answer's budget day, minutes
  left are the answer's minus the whole minutes used since (difference of the totals in whole
  minutes, as the server counts), never more than the answer gave; windows and the next change come
  from `rules.Evaluate`. After the budget day rolled over, `rules.Evaluate` runs with the stored
  rules and the local usage of the new day, which gives that weekday's full budget.
