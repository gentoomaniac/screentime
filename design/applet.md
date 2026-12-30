# Plasma applet and time requests

Decided with the user on 2026-12-30.

## Applet

A Plasma 6 plasmoid in plain QML (no C++), installed system-wide with the client package. It runs
as the child and asks the root client over the check socket, which answers only about the caller
(SO_PEERCRED). It runs `screentime-client status --json` every few seconds and
`screentime-client request ...` for a request.

- **Panel:** a ring like a clock face that empties as the time left runs down, with the time left
  in it ("1:23"); its colour changes near the end; a grant shows as a mark. Unmanaged users see a
  neutral icon.
- **On click:** the week as a calendar: one column per weekday with the allowed and denied
  windows as blocks and the day's budget; today with the time used, a "now" line and an active
  grant. Below it a "Request more time" button.
- **When locked:** the child can't reach the panel, so the warning notifications also carry an
  "Ask for more time" action (for 30 min, no note; see [client.md](client.md), Time requests).

## Requests

- The child picks 15 min, 30 min, 1 h, 2 h, 3 h or the rest of the day, with an optional short
  note. One open request per child; a new one replaces it.
- The client passes it to the server with the next poll. The parent is told on the web page only
  (overview and child page) for now; push (e.g. ntfy) later.
- **Approve** opens a grant with the asked span and the "counts toward the limit" checkbox
  (checked by default), adjustable before confirming. **Deny** closes it. The answer goes back with
  the poll, and the child gets a notification.
- The grant spans on the web page grow to the same list: 15 min, 30 min, 1 h, 2 h, 3 h, rest of
  the day.

## Socket commands (T15)

The check socket ([client.md](client.md), Login check) takes three one-line requests. The caller is
told apart by `SO_PEERCRED`, with the same rule for all: root may ask about anybody, everybody else
only about their own account (`error not allowed`).

- `check <user>`: the login check, unchanged.
- `status` or `status <user>`: one JSON line about the caller; root may name a user. The CLI is
  `screentime-client status --json [user]`; as root, without an answer from the socket, it falls
  back to the state file.
- `request <span> <note>`: queues a request for the caller. `<span>` is `15`, `30`, `60`, `120`,
  `180` or `day`; the note is optional, at most 200 characters after trimming, printable
  characters only (no tabs, control characters or invalid UTF-8). The answer is `ok` or
  `error <what>`: `error not managed` for a user the server doesn't limit, `error too soon` for a
  second request within a minute of the last one (kept in memory, per user). A new request replaces the open one.
  The CLI is `screentime-client request <span> [--note ...]`.

A request is at most 813 bytes (a 200-character note of 4-byte characters) and an answer at most
16 KiB; the other per-connection limits stay.

### The status JSON

```json
{"managed":true,"allowed":true,"minutes_left":100,"budget_day":"2026-12-29","used_minutes":10,
 "next_change":"2026-12-29T13:40:00Z",
 "grant":{"until":"2026-12-29T12:30:00Z","counts":true},
 "rules":{"reset_minute":0,"days":[
   {"budget_minutes":90,"allowed":[],"denied":[]}, "... 7 days, 0 is Sunday ..."]},
 "request":{"span_minutes":60,"note":"homework","made":"2026-12-29T11:59:00Z","state":"approved"},
 "answer":{"state":"approved","span_minutes":30}}
```

- `managed`, `allowed`, `minutes_left` and `used_minutes` are always there. An unmanaged user (the
  server has no rules for it) is `{"managed":false,"allowed":true,"minutes_left":0,"used_minutes":0}`
  and nothing else.
- `reason` (only when not allowed): `budget_used_up`, `denied_window` or `outside_allowed_window`.
- `budget_day` is the child's current budget day; `used_minutes` what was counted on it here.
- `next_change` (RFC 3339 in the server's time zone) is when to look again: a window opens or
  closes, the budget runs out if use goes on, or a new budget day starts. It can come early, never
  late.
- `grant` is there only while a grant is active.
- `rules.days` has 7 entries, indexed like Go's `time.Weekday` (0 is Sunday): the budget in
  minutes of the budget day that starts on that weekday, and the allowed and denied windows of the
  calendar weekday as `{"start":540,"end":660}` in minutes since midnight (start inclusive, end
  exclusive). No allowed windows means open all day. `reset_minute` is when a budget day starts.
- `request` is the user's latest request: `span_minutes` 0 is the rest of the day, `state` is
  `pending`, `approved` or `denied`. `answer` appears once it is not pending; its `span_minutes` is
  what the parent granted (0: the rest of the day), which can differ from what was asked.
  Both stay until the next request replaces them.

New fields may be added; the existing ones keep their meaning.

## The applet as built (T16)

The plasmoid is in `applet/` (id `net.gentoomaniac.screentime`). `contents/code/logic.js` holds
everything that can be tested without a GUI; the QML only draws and wires.

- **Data source:** `Plasma5Support.DataSource` with the `executable` engine. Plasma 6 has no
  type that starts a program with an argument list, and this is what the stock applets use. It
  runs one command line through the shell, so `logic.js` single-quotes the client path and the
  note (`'` becomes `'\''`), and passes the note as `--note=<quoted>` so a note starting with `-`
  is no option. The span is checked against the six allowed values.
- **Refresh:** `status --json` every 5 s (skipped while the last one still runs) and once more
  right after a request. A failed command, empty output or bad JSON is the "unknown" state: the
  neutral icon and "Screen time unknown".
- **Client path:** config entry `clientPath`, default `/usr/bin/screentime-client` (no settings
  page yet; edit it in `plasma-org.kde.plasma.desktop-appletsrc` or use a stand-in for tests).
- **Ring:** the arc is `minutes_left / max(budget, used + left)`: extra minutes the parent added
  show up as `used + left` above the plain budget, so they are in the whole. The budget is that
  of the budget day (`budget_day`'s weekday). Text: `1:23` from an hour on, plain minutes below.
- **Colours:** Kirigami theme colours. The arc is the highlight colour, the neutral (attention)
  colour under 10 minutes, and at 0 the whole ring turns the negative colour. A grant is a dot in
  the positive colour at the ring's corner. In the week view allowed windows are positive, denied
  ones negative, gaps (not allowed, not denied) stay empty.
- **Week view:** columns Monday first, day names from the system locale (`Qt.locale()`), an axis
  every 6 h, the "now" line moves every 30 s. The used time is shown under today's budget.
- **Request:** a note is counted in code points, as the client counts, and cut at 200.
  `error too soon` shows as "Wait a minute before you ask again".
- Tests: `qmltestrunner -input applet/tests` (needs `QT_QPA_PLATFORM=offscreen`).
