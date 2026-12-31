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
- **Login check:** see "Login check" below; the PAM lines are in [docs/pam.md](../docs/pam.md).
- **Config:** see "Polling and the stored answer" below.

## Counting and local state

Decided with the user on 2026-12-29 (T6).

- **Which time counts:** per uid, a second counts if the uid has at least one session of class
  `user` that is either on a seat, `Active` (in front) and not `LockedHint`, or without a seat
  (SSH, remote) and present. A background session on another VT does not count, so a sibling's
  session is not charged. Several sessions of one uid on one computer count once. All uids with
  sessions are counted and later reported; the server ignores unlinked ones.
- **Clock:** a tick (default 1 s) adds the monotonic time since the last one, so a changed wall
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
- **Use after the time is up** (T13, user, 2026-12-29): to keep it visible, not to lock harder.
  Per uid and budget day, the seconds that count as used (same rule, same tick) while
  `State.Status` says the managed uid is not allowed (budget used up, a window closed, a denied
  window) also go into `overtime_seconds`. The status is the one before the tick's seconds are
  added, so the tick that uses up the last minute is not overtime. An unmanaged uid has no limits
  and no overtime; a status that can't be worked out is not held against the user. It is kept
  and pruned like the used seconds, and an old state file without it reads as none.
- **Hourly use** (T17, stats.md): the seconds that count as used (same rule, same tick) also go into
  `hour_seconds`: per budget day, 24 slots, the wall-clock hour in the uid's rules time zone (local
  until known). A tick belongs to the hour it ends in, like the budget day. Kept and pruned like
  the used seconds; an old state file without it reads as none. The poll reports whole minutes
  per hour (see below).
  An hour holds at most 3600 s: when the clocks go back, the repeated hour is one slot, not two.
- **Grants:** while the user's stored grant is active and doesn't count, its time is not counted
  at all. The check uses the wall time at the end of the tick, like the budget day: the tick that
  ends exactly when the grant does counts whole, and a grant that arrives with a poll does not
  take back time counted before it. A counting grant is counted as usual.
- **State file:** JSON, `/var/lib/screentime/state.json` (`--state-file`), directory 0700, file
  0600, replaced atomically, written every 30 s and on shutdown. It holds the format version and,
  per uid, the rules slot (reset minute, time zone), the used and overtime seconds and the used
  seconds per wall-clock hour per budget
  day, the current budget day and the one before it (days after it stay, so a clock set back loses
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
  rounded down), the overtime minutes (the same, from the overtime seconds), the minutes per hour
  (the same, from the hour seconds, only hours with a whole minute) and the admin flag. The admin flag is `sudo -n -l -U <user>` run as root: true if
  it lists commands the user may run, cached per uid for 5 minutes; a missing sudo, a timeout (5 s)
  or an unknown account means false. It also sends the system information about the computer
  (`GatherSystemInfo`, protocol.md), read once at start through a `SystemSource` (so tests use a
  fake machine, never the real `/proc`) and repeated in every poll. A field it cannot read stays
  empty and is logged once, at start; the poll never fails over it. The host name is not re-read
  while the client runs.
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
  rules and the local usage of the new day, which gives that weekday's full budget. The answer's
  grant goes into the rules as it is, so it keeps working offline until its end, and `status`
  prints it.

## Enforcement

Decided with the user on 2026-12-29 (T8).

- **Loop:** every tick (1 s, so a session unlocked while out of time is locked again within a second), for each uid that has a session of class `user` and is managed,
  take `State.Status(uid, now)`. Unmanaged uids are never touched. If logind can't be read the
  tick is skipped (logged as an error); commands stay queued.
- **Warnings:** at each of the answer's warning minutes (default 10 and 2) once per uid and budget
  day, when the minutes left, or the minutes until a window closes, fall to or below it. If
  several thresholds are passed at once, only the lowest is sent. "10 minutes of screen time left"
  or "Screen time ends at 17:00" (a window closing, or a grant that lifts it ending, is found by
  asking the status at the next change, and at the ones after it while use stays allowed, up to 8
  steps). Sent thresholds are kept in memory: after a restart a warning may come again.
- **Out of time or outside a window:** on the first tick, all lockable sessions of the uid that
  are not locked are locked (`LockSession`) and each session gets a notice. Lockable means a
  logind session on a seat that is not of type `tty`: the desktop. A text console and SSH sessions
  can't be locked and only get the message. A terminal inside the desktop (Konsole) is no logind
  session; it belongs to the desktop session and is never ended on its own. The time is remembered
  (monotonic, in memory). A desktop session unlocked while the uid is still not allowed is locked
  again on the next tick (so within a second); on a desktop that does not set `LockedHint` the
  lock is therefore requested again every tick (logged at info the first time per session and
  out-of-time period, at debug after that; a "lock now" command always at info).
- **Logging out after the grace minutes:** text console and SSH sessions are always terminated
  once the grace minutes have passed and the uid is still not allowed, with the TTY messages.
  Desktop sessions are terminated only if the child's "log out after the grace period" setting
  (`logout_after_grace`, off by default) is on; otherwise they stay locked, and locked again, as
  long as no time is left, and the client never ends them on its own. If time comes back first
  (extra minutes, a window opens), nothing more happens and the mark is cleared; running out
  again starts a new grace period.
- **The grace period is per uid and budget day, not per login:** the mark stays while the uid is
  not allowed, with sessions or without. Logging out and in again does not renew it, and a login
  after it has run out is locked and told, and with logging out on also ended at once. The mark
  goes when the uid is allowed again, becomes unmanaged, or a new budget day starts. Every new
  session of a uid out of time gets its own notice, once: "You will be logged out in N minutes"
  (or "You are being logged out" once the grace period is over) for a session that will really be
  ended, "Screen time is over. The screen stays locked." for a desktop session when logging out
  is off. A restart of the client starts the grace period again.
- **Commands:** only for managed uids (others are ignored, logged at debug). "lock now" locks the
  lockable sessions once (the child may unlock if time is left: it is a lock, not a limit); "log out
  now" terminates all the uid's sessions at once.
- **Notifications:** a graphical session (x11, wayland, mir) gets one desktop notification per
  uid, urgency critical for the out-of-time notice. The root service runs
  `runuser -u <name> -- <own binary> notify --title=... --body=...` with a minimal environment and
  `DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/<uid>/bus`; the hidden `notify` subcommand calls
  `org.freedesktop.Notifications.Notify` on that bus. Timeout 5 s (65 s for a notice with an action, see Time requests), enforced by killing the whole
  process group of `runuser` (its child outlives a kill of `runuser` alone); a failure is logged
  as a warning and never stops enforcement. Other sessions with a TTY (text console, SSH pty) get a
  `wall`-style line written to the device, opened write-only with `O_NOCTTY|O_NONBLOCK` and a 1 s write deadline (a terminal that does
  not take it is given up on, logged at debug), and only
  if the path is a character device under `/dev/tty*` or `/dev/pts/*`. An SSH session without a
  pty can't be reached.
- **Test mode** (T27): see "Test mode" below. `screentime-client run --dry-run` forces it
  locally, whatever the server says.

## Test mode

Decided with the user on 2026-12-31 (T27): "connects and behaves normally but never actually locks
the device, so we can set it up and do a test run, and arm the system once it works as expected."
The parents set the mode per computer on its page; the protocol side is in
[protocol.md](protocol.md), why a child can't enter it in [security.md](security.md).

- **What stays:** polling, counting, reporting, time requests, the `status` and `request` socket
  commands and the applet work as always.
- **What stops:** no lock, no log out (not even for the parent's Lock now and Log out commands), no
  desktop notification, no terminal message, and the login check always allows. Each of them is
  logged at info level as "test mode: would ..." (the check: "would deny <user>").
- **Where the mode comes from:** the last `PollResponse.mode`, kept in the state file (`mode`:
  `test` or `armed`) so the check fallback and a restart without the server use it. A state file
  with no mode counts as test mode, so a fresh install enforces nothing until the parents arm it,
  except one that already holds answers: it comes from a client that enforced, and `ReadState`
  reads it as armed, so an upgrade never silently stops enforcement. An answer without a mode (a
  server older than test mode) leaves a stored mode alone and makes an unset one armed, as such a
  server's computers always enforced.
- **Which mode applies:** `--dry-run` wins over the server and is not stored, so the state file
  still holds what the server chose. The poll reports the mode that is really applied
  (`applied_mode`), so the parents' page shows armed only once the computer does.
- **Changing mode:** the enforcer forgets its warnings and out-of-time marks, so arming starts a
  new grace period (what was only simulated was never told) and going back to test mode drops
  them too.
- **Test mode in the check fallback:** `check` without the socket reads the mode from the state
  file like everything else; it allows and logs "would deny". `--dry-run` does not reach it, being
  a flag of the running service.

## Action events

Decided with the user on 2026-12-31 (T27). Every action of the enforcer and the login check is
also queued as an event for the server's log ([protocol.md](protocol.md)), in both modes: real in
armed mode, `simulated` in test mode, so the log stays useful after arming.

- **What is recorded:** a lock (once per session and out-of-time period, not on each re-lock; the
  parent's Lock now every time), a log out (once per session and period; the grace period's end or
  the parent's command), each desktop notification and terminal message (its text), and a login
  the check refused or, in test mode, would have refused (at most one per user and minute, as the
  lock screen asks on every password try). The text of a lock or log out is the reason ("time used
  up", "outside the allowed hours", "Lock now from the parents"). An action that failed is logged as
  an error and not recorded.
- **The queue:** in the state file (`events`, with `last_event_seq`), numbered by the client,
  written with the state every 30 s, so a crash loses at most that much of the log. The poller
  sends all of it in every poll and drops what `acked_event_seq` covers. At 1000 events the
  oldest 100 are replaced by one `events_dropped` marker (with their seq, counting the events it
  stands for), so a server that is away for long costs a bounded file. A lost state file starts
  counting from the server's ack, from the first answer on: events made before that answer could
  be taken for repeats and ignored.
- **Not recorded:** the check without the socket (the `check` process, as the state file's
  reader, writes nothing; the line goes to the log: "would deny"). That is the client being down.

## Time requests

Decided with the user on 2026-12-30 (T15), see [applet.md](applet.md) for the socket side.

- **Open request:** the socket's `request` stores one per uid in the state file (`request`: id,
  span, note, made, state), replacing the one before. While it is pending the poller puts it on
  the newest budget day's report of the uid, in every poll, until the answer shows it was decided
  ([protocol.md](protocol.md)). A user with no counted time still reports it, on the answer's budget day with 0 minutes.
- **Answer:** an answer whose id is the user's pending request and whose state is approved or
  denied closes it (state `approved` or `denied`, with the granted minutes) and it stays in the
  state file, so `status` shows it until the next request. An answer for another id, or still
  pending, changes nothing. The grant itself arrives as usual with the answer's grant fields.
- **Told once:** the enforcer tells a user who is logged in how the request ended, once ("Your
  request for 1 hour was approved", "... was not approved", "... was approved for 30 min" if the
  parent changed the span), by the usual notification path. The request is then marked
  `notified` in the state; an answer that comes while nobody is logged in is told at the next
  login.
- **"Ask for more time" action:** the warning notifications (not the out-of-time notice) carry
  this action. `notify --ask-for-time` adds it, then waits up to 60 s on the user's session bus for
  `ActionInvoked` of its own notification id (or `NotificationClosed`), and on a click sends
  `request 30` through the socket as the user, with no note. The root service doesn't wait for it:
  it starts the helper beside the enforcer loop and logs only a failure (warning). Its timeout is
  65 s, not the 5 s of the other notifications: those 5 s would kill the helper's process group
  before anybody could click. The helper is killed when the service stops (its context ends; shutdown waits for it to be gone), so a click
  after a client restart is lost, and so is one after the 60 s.

## Login check

Decided with the user on 2026-12-29 (T9); how to set it up is in [docs/pam.md](../docs/pam.md).
Since T15 the same socket also answers `status` and `request` for the applet, with the same
caller rule and limits ([applet.md](applet.md)); the request is kept per user in the state file
(`request`), replaced by a new one.

- **Socket:** `run` listens on `/run/screentime/check.sock` (`--socket`), directory 0755 and
  socket 0666, owned by the client's user (root). The caller's uid comes from the kernel
  (`SO_PEERCRED`): root may ask about any user, everybody else only about their own account, anything
  else is answered `error not allowed` and logged as a warning. That is what lets KDE's lock
  screen, which runs as the child, check itself. A stale socket file is replaced; anything else at
  the path is refused, which is logged as an error and does not stop counting or enforcing. One
  request per connection, the line `check <username>`, at most 813 bytes, read within 2 s. The
  answer is `allow`, `deny <reason>` (the `rules.Reason`) or `error <what>` for a malformed,
  oversized, cut-off or timed-out request, an unknown caller or a name that is not the caller's.
- **Open to everybody, so it must survive them:** at most 32 requests are served at once; further
  connections are closed unanswered (logged at debug, at most once a second), and the asker decides
  for itself. A failed accept is logged and retried after 5 ms, doubling up to 1 s, as net/http
  does. A request has 4 s in all: the decision (with the user name lookup, which can hang on an
  unreachable directory service) runs in a goroutine the request waits for with a timer; on expiry
  it is answered `error timeout`, the slot is freed and shutdown does not wait for it.
- **Decision:** `State.Status(uid, now)` of the running counter: a managed uid that is not allowed
  is denied; unmanaged, unknown user names and a status that can't be worked out (logged) are
  allowed, as the check must never lock out the parents too. Grants and extra minutes count at
  once, since Status has them.
- **CLI:** `screentime-client check [user]` (`--socket`, `--state-file`; the user from `PAM_USER`,
  and `PAM_SERVICE` for the log) asks the socket within 3 s and exits 0 (allow) or 1 (deny, the
  reason on stderr). Without an answer (socket unreachable, an `error` answer, anything else,
  timeout) it reads the state file and decides with the same `Status`: fail closed for a uid the
  stored answer names as managed and out of time, open for all others, including a missing, empty,
  corrupt or unreadable state file (logged; a non-root caller can't read it, so it always allows
  there). With no user at all it allows and logs an error, so a broken PAM line locks nobody out.
  The whole check, syslog setup and logging included, has a deadline of 5 s (a user lookup can hang
  on an unreachable directory service, syslog can block); on expiry it allows at once and exits 0
  without logging, as the log may be what hangs. When asked by PAM (`PAM_SERVICE` set) the log
  goes to syslog (tag `screentime-check`), stderr only if syslog can't be reached, because
  `pam_exec` with `stdout` shows stderr at the login prompt: the denial is the only line there.
- **PAM phase:** `pam_exec` runs as root for `sddm`, `login` and `sshd`, in the account stack. KDE's
  lock screen (kscreenlocker 6.7.5, checked in its source) runs only `pam_authenticate` and
  `pam_setcred`, no account phase, so its hook goes in the auth stack of `kde` (and
  `kde-fingerprint`, `kde-smartcard`), where `pam_exec` runs as the child and asks about itself.
  With the client down it allows; the enforcer's re-locking (above) covers that.
- **The `screentime` group guards every PAM line:** `pam_exec` fails the same way for a denial and
  for a missing or broken binary, so the check can't tell root from a child by itself. Each check
  line therefore comes behind a `pam_succeed_if.so user notingroup screentime` that skips it for
  everybody not in the group. The parent adds the children's accounts to the group as a setup step
  (T10's install doc); root and every other account never run the check, so a broken installation
  can only affect the children.
