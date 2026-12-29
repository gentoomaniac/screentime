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
