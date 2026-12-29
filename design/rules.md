# Rules and budget

Decided with the user on 2026-12-29. Kept basic on purpose: baseline rules first, more later.

## When a login may be used

All three must hold:

1. it is inside an allowed time window, or the day has no allowed windows at all (open all day);
2. it is outside every denied time window (deny always wins);
3. budget is left.

Allowed windows add up (9–11 plus 15–17). Windows are clock times on a weekday; a window does
not cross midnight in v1 (use 22–24 and 0–1).

## Budget

- A budget in minutes per weekday, per child.
- **Budget day:** runs from the child's reset time (default 00:00) to the next one. The
  weekday's budget applies from its reset time on: with a reset at 04:00, Saturday's budget runs
  from Saturday 04:00 to Sunday 04:00.
- The calendar day itself starts at midnight in the server's time zone.
- **Shared or own:** a login counts toward the child's shared budget, or has a budget of its own
  (set on the login).
- Logins in use at the same time on several computers all count: two computers for 10 minutes
  use 20 minutes.
- **Extra minutes** the parent adds count toward the current budget day.

## What counts as used

Time in a session that is not locked. The client reads the lock from logind's `LockedHint`,
which KDE (and GNOME) set. TTY and SSH sessions have no lock, so all their time counts. No other
idle detection in v1.

## When time runs out, or a window closes

1. Warnings beforehand, at configurable times (default 10 and 2 minutes left): a desktop
   notification on KDE, a `wall`-style message on a TTY or over SSH.
2. The session is locked.
3. After a grace period (default 10 minutes) it is logged out.

New logins are refused by the login check.

## Grants ("unlock for an hour")

Decided with the user on 2026-12-29 (T11). Like "one more hour" on an iPad: the parent unlocks a
child for a time span from now (15 min, 30 min, 1 h, or until the end of the budget day), from
the overview or the child's page. It ends on its own. One active grant per child; a new one
replaces it.

- **Counts toward the limit:** lifts the time windows (allowed and denied) for its span. The time
  used comes off the budget as usual, and an empty budget still ends it.
- **Doesn't count:** lifts the windows and the budget for its span, and the time used then is
  not counted at all.

"Add minutes" stays separate: it raises the day's budget, a grant is a time span. The server
sends the active grant (end time, counts or not) with each answer, so an offline client keeps it
and doesn't count free time.
