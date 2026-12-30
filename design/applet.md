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
  "Ask for more time" action.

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
