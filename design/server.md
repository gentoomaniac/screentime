# Server

Decided with the user on 2026-12-29.

One Go program on the home server: SQLite for storage, plain server-rendered HTML for the
parents, and the Connect API for the clients.

## Web page in v1

- Each child's time used and left today, and the computers they are on right now.
- Use after the time was up (T13): per child, in the warning style, "Used 12 min after time was
  up" on the overview for the current budget day (the sum over all the child's logins, only when
  above 0), and on the child's page a list of the last 7 budget days that have any, newest first. Days after
  the current budget day (reports of a client whose clock is ahead) are never shown.
  It only shows; nothing is locked harder because of it.
- Add minutes for today: a dialog (15, 30, 60 min presets and a number field).
- Lock now / log out all sessions: in the overview card's ⋮ menu and as buttons on the child's profile, each
  behind a confirmation dialog.
- Unlock for a time span (grants, `design/rules.md`): a dialog on the overview and the child's profile
  with the six spans (15 min, 30 min, 1 hour, 2 hours, 3 hours, rest of the day; 1 hour chosen) and a
  "counts toward the limit" checkbox that is **checked by default**: forgetting it costs the child
  budget, not the parent's limits. It says what counting means, when the grant would end (the server
  computes the end of every span; "rest of the day" ends at the child's next reset; the other spans
  count from the moment the form is posted, so the shown time is "about") and which active grant it
  replaces. When every budget that applies is used up, it says that a counting grant adds no
  time; counting is never unticked for the parent. The active grant shows with its end time and kind,
  and an "End…" button behind a confirmation. A new grant replaces the old one. The forms post to the
  child's page, which is where the redirect goes.
- Time requests (T15, [applet.md](applet.md)): a child's pending request shows on the overview and
  the child page as "Anna asks for 1 hour: finishing homework" with the time it was made (notes are
  escaped by `html/template`). **Review** is a link to `/children/<id>?approve=<request>`, which is
  also the URL of the push notification: a page with the grant form for that request (asked span
  chosen, counting checked, end time, the grant it replaces) and **Deny** / **Approve**. Approving
  (POST, CSRF, redirect) sets the grant and marks the request approved with the span of the grant, in
  one transaction; **Deny** is a POST that marks it denied. If the request was answered or replaced
  meanwhile, the page says "This request changed; nothing was approved" with the current state, and
  a POST for it changes nothing and says the same.
- Edit a child's budget per weekday, reset time, and allowed and denied windows.
- Add computers (shows the token and certificate fingerprint) and link logins to children.
- A warning next to a computer where the child has admin rights: "can get around the limits".

## Login

One master password for v1. Separate parent accounts and Google login later (the Trello/Lane
project already has both; ask there when we get to it).

- **Password:** `screentime-server set-password` (asks twice without echo, or `--stdin`; at least
  8 characters) stores a bcrypt hash in the database (`settings` table), so a new password
  works without a restart. While none is set the web page only says to run `set-password`; the
  API works.
- **Sessions:** after the login form the server gives a random 256-bit ID in a cookie (`Secure`,
  `HttpOnly`, `SameSite=Strict`, path `/`). Sessions live in memory (a restart logs everybody
  out) and end after 30 days without use; logout ends one at once. A session belongs to the
  password hash it was made with, so `set-password` (another process) ends all of them.
- **CSRF:** every POST form carries a per-session token, compared in constant time, and a POST
  whose `Origin` header names another host is refused. The login form has no token (there is no
  session yet); `SameSite=Strict` and the Origin check cover it.
- **Rate limiting:** 5 failed logins per client in 15 minutes, in memory, then logins from that
  client are refused until the window has passed; a right password clears the client's count.
  Each attempt is counted before the password is checked, so parallel guesses cannot slip
  through. A client is the TCP peer's address, with IPv6 grouped by /64. Behind a reverse proxy
  that is the proxy for everybody, so `--trusted-proxies` / `SCREENTIME_TRUSTED_PROXIES` lists
  the proxies' addresses or CIDR ranges (empty by default): for a request from one of them the
  client is the first address in `X-Forwarded-For` that is not a trusted proxy, read from the
  right, since only what the proxies appended can be believed. An entry that is no address ends
  the reading, as does a header of trusted proxies only: the answer is then the last trusted
  address read before it, or the peer. Entries with a port (`1.2.3.4:5678`) count as
  no address; only bare addresses are supported. A request from anyone else keeps its peer address,
  whatever the header says. There is no limit over all clients together, so a
  child on the home network cannot lock the parent out. The CPU is protected instead: at most 2
  bcrypt checks run at a time, the other logins wait.
- **Pages:** overview, one page per child, computers, one page per computer (`/computers/<id>`,
  T26: the reported system information with "Up since" in the server's time zone and memory in
  whole GB of `MemTotal`; "Not reported yet" until the first poll, "The client is older than this
  server" when polls come without it; per child with a login on it the minutes of the current
  budget day, the last 7 and the last 30 budget days, and the daily graph of the child's page
  with this computer as its only series against the child's shared budget over all computers.
  Children with statistics off have only the last two budget days). Server-rendered with `html/template` (never cached).
  The look and the JavaScript (Material 3, pickers, menus, dialogs; JavaScript may be required)
  are in [web-ui.md](web-ui.md); push is turned on through `/static/push.js` on the settings page. The manifest, icons and service
  worker are public files (the browser fetches them without the session); the CSRF token is also
  in a `<meta>` tag for push.js (design/push.md). Times are in the server's time zone. A
  login counts as on now if its computer reported it within the last 2 minutes. The numbers on
  the overview come from the same function as the Poll answer. Every change is a POST followed
  by a redirect, except adding a computer: its token is not stored, so the response to that POST
  shows it once. Unlinking a login or removing a computer also deletes the usage it reported.
  Everything that cannot be undone (log out, lock, end an unlock, unlink, remove a computer or a
  notification device, statistics off) asks first, in a dialog that names the child and the effect;
  approving a request does not.
  Pages and static files carry `X-Content-Type-Options: nosniff`.
  What a POST did is told by a snackbar on the page the redirect leads to: the message is kept in
  the logged-in session (not in a cookie the browser could make up), shown once, then forgotten.
- A login's own budget is one number for every weekday on the web page; the store can hold one
  per weekday.

## Network

Home network only. Access from outside is up to the user: their own reverse proxy with TLS, or a
VPN. The docs say so.

## Model

Stored in SQLite (`pkg/store`, schema migrations in code, version in `PRAGMA user_version`).

- **Child:** name, reset minute, budget per weekday, allowed and denied windows per weekday,
  warning minutes (default 10 and 2), grace minutes (default 10) and "log out after the grace
  period" (off by default, a checkbox on the child page; see rules.md). A new child gets 120
  minutes every day, reset at 00:00 and no windows.
- **Computer:** name and the SHA-256 of its token (32 random bytes, shown once, base64url). It
  also keeps what its client reports about the machine (host name, OS, kernel, architecture, CPU,
  memory, boot time, client version; T26, protocol.md) and when it last polled. Poll stores the
  information only when it differs from what is stored, and sets the poll time every time; a
  poll without information keeps the stored one. "Reported" means the client version is set,
  which every reporting client sends. It also has its **mode** (T27): `armed`, or test mode (the
  default of a computer added now; the computers that exist when the migration runs stay armed,
  so an upgrade never stops enforcement), and the mode its client said it applies in its last
  poll (`applied_mode`: test, armed, or empty for a client that says none, which is one older than
  test mode and enforces anyway). The answer carries the chosen mode; the page shows the applied
  one ([web-ui.md](web-ui.md)).
- **Computer events** (T27): the log of what a computer's client did or, in test mode, would have
  done, one row per computer and client seq (kind, time, uid, simulated, text). A poll's events
  are inserted ignoring a seq the computer already has, so a repeat changes nothing, and the answer
  acknowledges the highest seq stored for the computer. Like system information they are never
  trusted: text is cleaned and cut like it (`cleanText`), an event with no seq, a seq that does not
  fit a signed 64-bit number or an unknown kind is dropped, a missing time or one in the future is
  taken as now, and a poll counts at most 1000 events. They are deleted after 30 days, with the
  history prune, whatever the retention setting, and with the computer.
- **Login:** a uid on a computer, linked to a child; optionally an own budget per weekday, in
  which case it doesn't count toward the child's shared budget (windows and reset still come from
  the child). It also holds the admin flag and when the client last reported it.
- **Usage:** per login and budget day, the total minutes and the part of them used while the login
  was not allowed to be used ("overtime", T13); a lower report never replaces a higher, for each of
  the two. The hourly use is kept the same way per login, budget day and hour (minutes, 0 to 23
  in the server time zone); unlinking a login deletes it.
- **Extra minutes:** per child and budget day. They add to the **shared budget only**: a login
  with an own budget doesn't get them in v1.
- **Grant:** one row per child (end, counts or not); a new one replaces it, an ended one is
  ignored. **Grant history** (T17): every grant set, by a parent or by approving a request, is also
  kept as a row (child, from, until, counts, the request id if any); ending or replacing a grant
  early records when. The grant row stays what enforcement reads.
- **Request:** one row per request, by child and id (id made by the client, span minutes with 0
  for the rest of the day, note, made, state, granted minutes, answered). A report with an open
  request adds a row if the child has none with that id, whatever the state of the one it has: a
  repeated report, a replaced request or an answered one changes nothing. `made` is the client's
  time, cut to the time of first receipt once (so a wrong clock can't keep later requests from
  being the newest). The child's current request is the newest row; only it can be approved or
  denied. It is sent back with the answer while pending, and for one day after being answered (the
  client may have been offline). Rows older than the retention (below) are deleted, and one that old is not stored again. A report
  with an invalid request (id, span, note, invalid UTF-8) is refused as a whole, like a bad budget
  day.
- **Retention** (T17): a setting on the Settings page, in `settings`: 90 days, 1 year (default), 2
  years or forever. Once at start and every 24 hours the server deletes, per child, what is older
  than that: usage, overtime, hourly use, extra minutes, grant history and requests. The
  shortest retention is far longer than the current and previous budget day and a running grant
  (which ends after now), so what enforcement needs is never deleted. Requests still in use stay
  whatever their age: the one the child's answer shows (pending, or answered less than 24 hours ago).
- **Statistics per child** (T17): on by default, a button on the child page (POST + CSRF). Off
  keeps only the child's current and previous budget day and no hourly use: Poll still stores the
  totals the limits need but drops the reported hours, and the daily prune deletes the rest
  whatever the retention. Turning it off asks with `confirm()` and deletes the older history at
  once (a running grant and the requests still in use stay; grants and requests are cut at the
  start of the previous budget day); turning it on again restores nothing.
- **Pending commands:** one row per login of the child when a command is made; the row is deleted
  when handed out to that login's computer, in the same transaction as the Poll answer.

## Running

`screentime-server serve` (`--listen`, `--data-dir`, `--time-zone`, `--tls-cert`/`--tls-key`,
`--tls-name`) serves the Connect API and the web page over HTTPS on one listener. `add-computer`,
`add-child`, `link-login` and `list` do from the command line what the web page does. Without a configured certificate the server
makes a self-signed one in the data dir on first start (guarded by a file lock, so `serve` and
`add-computer` can start together); `add-computer` makes it too if it is missing, so the
fingerprint it prints is the one `serve` uses. `--tls-name` only matters when the certificate is
first made: to change the names, delete the certificate and key and add the clients again with the
new fingerprint. The time zone defaults to the machine's
and must have an IANA name; the Docker image has none, so there it must be set.

The Docker image (`Dockerfile`, a static binary on distroless, uid 65532, data in the volume `/data`) is the same `serve` with `SCREENTIME_DATA_DIR=/data`; admin commands run through `docker exec`.
