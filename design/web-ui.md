# Parents' web page: Material 3 redesign

Decided with the user on 2026-12-30. Input: a design proposal by GPT (gpt-6.1-sol), adapted here.
Replaces the plain look of the pages in design/server.md; what the pages can do stays as there.

## Decisions

- **Material 3 through [Beer CSS](https://github.com/beercss/beercss)** (MIT), pinned and vendored
  into the binary (`pkg/server/static`, license kept), no CDN at run time, no web fonts from
  elsewhere. Icons: Material Symbols as a vendored font or the SVGs we need, also embedded.
- **Our own small Material time picker** (dialog with hour/minute entry, keyboard and direct typing)
  and our own menus, dialogs and snackbars where Beer CSS has none that fit.
- **JavaScript may be required.** The page no longer has to work without it (user, 2026-12-30).
  It stays server-rendered with `html/template` and plain form POSTs with CSRF; JavaScript adds
  the pickers, menus, dialogs, tabs and snackbars. No SPA framework.
- Seed colour teal `#006A6A` with blue accents from the logo; light and dark following the system,
  with a System/Light/Dark choice in Settings. Works at 360 px, keyboard and screen reader, WCAG AA.

## Structure

Three destinations: **Overview, Computers, Settings**. Phone: bottom navigation; from about 840 px
a navigation rail. "Sign out of parent page" lives in Settings (not to be confused with logging a
child out).

- **Overview:** pending requests on top ("Anna asks for 1 hour · Review"), then one card per child
  in a stable order (requests never reorder the cards): time left as a ring and number, used / today's
  budget, separate own-budget logins as their own rows, the active grant ("Unlocked until 19:15 ·
  counts · End…"), computers reported within 2 minutes, use after time was up when above 0.
  Visible actions: **Add minutes**, **Unlock…**; the ⋮ menu: Lock now…, Log out all sessions….
  The name and the ring with its numbers are links to the child's profile. "Add child" sits below
  the cards.
- **Child profile** (`/children/<id>`, T25, 2026-12-31): clicking a child opens the statistics
  first, then the tabs that change rules. A header, the same on every tab, shows today's state as
  the overview card does (the same template parts: ring, state, own budgets, the active grant with
  End…, computers reported lately, admin warnings), the open request, and **all four actions as
  buttons, never in a menu**: Add minutes…, Unlock…, Lock now…, Log out all sessions…. Below it two
  tabs (real links, `aria-current`): **Statistics** (default; the graphs with a data table each,
  range 7d/30d/90d/1y, the collection setting, and the list "After the time was up") and **Rules**
  (weekly editor, reset, warnings, grace, logout policy).
- **Computers:** add computer (the one-time token page stays), link logins, own budgets, admin
  warnings; ⋮ per computer: Link login, Remove computer…; per login: Unlink…. Each computer's name
  links to its page, and a line under it says "OS · last report 5 min ago" ("Not reported yet"
  before its first poll).
- **Computer page** (`/computers/<id>`, T26): a table of the system information (Name, Host name,
  OS, Kernel, Architecture, CPU, Memory, Up since, Client version, Last report "x ago"; "Unknown"
  for what the client could not read), a message while there is none, then **Who used it**: a table
  per child (today, 7 days, 30 days, in minutes) and per child the daily graph with its data table.
  The ⋮ actions stay on the Computers page; the computer page links there.
- **Mode and Activity on the computer page** (T27): at the top, **Mode** says what the computer
  does, as its client confirmed it: "Armed", "Test mode" (with a sentence that nothing is locked,
  logged out, shown or refused) or "Not checked in yet". A button offers the other mode, **Arm…**
  or **Back to test mode…**, behind a confirm dialog that says what happens ("From its next
  check-in Laptop locks, logs out and refuses logins for real."); the choice applies at the
  client's next poll. Until the client confirms it the page says "Arming requested; applies when
  Laptop next checks in." (or "Back to test mode requested ...") and keeps showing the confirmed
  mode, never "Armed" ahead of the client. A client that confirms no mode is older than 0.4 and
  enforces whatever was chosen: "This client is older than 0.4 and enforces anyway." Below it,
  **Activity, last 7 days**: newest first, time and a sentence naming the child through the login
  ("Would lock Anna's session · time used up", "Locked Anna's session · ..."; "uid 1005" for a
  uid nobody is linked to), at most 200 entries, a hint when empty. A computer added now starts in
  test mode.
- **Test mode on the overview and the child profile** (T27): one warning line per linked computer
  in test mode, "Laptop is in test mode: nothing is locked", in the card's lines, so nobody takes a
  computer in test mode for enforcing. It goes once the computer confirms armed.
- **Settings:** retention, theme, notifications on this device, sign out.

## Key flows

- **Request review:** the push opens the prepared form directly: span (the six presets, the asked
  one chosen), "Counts toward the limit" checked with a line on what it means, the computed end
  time, "Replaces the current grant" if there is one, **Deny** / **Approve**. Tap the notification,
  tap Approve. A request answered or replaced meanwhile: "This request changed; nothing was
  approved", then the current state.
- **Unlock** opens with 1 hour and counting checked. When all applicable budgets are used up,
  say that a counting grant adds no time; never untick counting silently.
- **Weekly rules editor:** day summaries (Mon 2 h | Tue 2 h …), one day expanded: budget minutes,
  "All day" or "Selected windows" with start/end time pickers per window, Add/Remove, blocked
  windows the same way, an explicit "24:00" end. Copy day to… (target days unticked; budget and
  windows ticked) changes the draft; Save commits. Explain: no allowed windows = all day, blocked
  always wins; show the server time zone and the reset ("Budget day starts 04:00").
- **Confirmations** in our own dialogs naming the child and what happens: log out (unsaved work),
  lock (a one-off command, delivered when the computer next checks in), end grant, unlink/remove
  (deletes its usage), statistics off (deletes history). No extra confirmation for approving.
- **Feedback:** a snackbar after each POST/redirect saying exactly what happened ("Added 30 minutes
  to Anna's shared time for this budget day", "Logout queued; delivered when the computer next
  checks in"); never "Locked" without the computer confirming it. No server-side undo in this
  redesign; Undo only for unsaved draft edits.

## States

Text, icon and colour together: time left (teal ring + number), almost out (amber, below the first
warning), out (red "No time left"), blocked by the schedule (blocked-clock), lock requested (neutral,
"queued"), reported recently (presence dot + time), not counting grant (own icon, "doesn't count").
Charts keep their non-colour patterns.

## Phases

1. **Shell:** Beer CSS vendored, theme tokens, navigation (bottom bar / rail), overview cards,
   snackbar feedback; every existing POST kept. **Done (T21):** Beer CSS 5.0.3 (CSS only, no
   Beer JavaScript) vendored under `static/vendor/beercss-5.0.3/` without its CDN/font rules;
   icons are an SVG sprite (`static/icons.svg`, Material icons, Apache 2.0) instead of the
   450 KB icon font; `scripts/vendor-web-assets.sh` and `scripts/theme-tokens.mjs` rebuild them.
   The theme choice lives in the browser's localStorage (`theme.js`, blocking at the top of
   `<body>`). Add minutes and Unlock… still use the child page's form and the preset buttons
   (Unlock… is a `<details>`) until phase 2.
2. **Decisions:** request review form from push, Unlock and Add minutes as dialogs, ⋮ menus,
   confirmation dialogs. **Done (T22):** the review is its own page at the push URL
   (`/children/<id>?approve=<request>`), not a dialog; Unlock and Add minutes are native
   `<dialog>`s opened with `showModal()` by `dialogs.js` (focus trap, Escape and focus return come
   from the browser plus a few lines), `forms.js` shows the end time of the chosen span (the server
   computes all of them) and the "adds no time" warning; the ⋮ menu (`menu.js`) is a menu button
   with arrow keys, Home/End, Escape, Tab and click-outside, no type-ahead; confirmations are one
   `confirm` template, no `confirm()` and no inline script anywhere. Beer CSS's dialog and menu
   transitions delay `visibility`, which keeps a freshly opened dialog or menu from taking the focus,
   so theme.css lets only opacity and transform transition.
3. **Child tabs and rules editor:** Today / Rules / Statistics, the time picker, structured windows,
   24:00, copy day. **Done (T23):**
   - The tabs are real links: `/children/<id>` (Today, and the push URL `?approve=`),
     `/children/<id>/rules`, `/children/<id>/statistics` (`?range=`). The old `?range=` on Today is
     sent on to Statistics. Only Statistics draws the charts and has the on/off setting. A refused
     POST shows the tab it came from; a saved one returns there.
   - T25 then dropped Today: Statistics is `/children/<id>` with `?range=`,
     `/children/<id>/statistics` answers 303 to it, and what Today showed is the profile header.
   - The rules form posts per day `budget-N`, `allowed-mode-N` (`all` or `selected`), and windows as
     two lists of the same length, `allowed-start-N`/`allowed-end-N` and `denied-start-N`/
     `denied-end-N` (an empty row is skipped; an end of `24:00` is minute 1440). `all` clears the
     day's allowed windows; `selected` without a window is refused. The server stays the authority and
     returns a refused form with the rows as typed, marking the days with a mistake.
   - The editor (`rules.js`) opens one day at a time from a row of summaries; Add/Remove windows;
     Copy <day> to... changes the draft only (the pure parts are in `rules-model.js`); leaving with
     unsaved changes asks (`beforeunload`); Reset draft reloads the saved rules.
   - The time picker (`timepicker.js`, clock arithmetic in `clock.js`) is one dialog in input mode
     (hour and minute fields, steppers, ArrowUp/Down, Enter, Escape), opened from a field's clock
     button or Alt+ArrowDown; the field stays a text input. There is no clock-dial mode.
   - Under All day the allowed-window rows are disabled (not validated, not posted). A bad time in a
     day that is not shown opens that day (an `invalid` listener) before the browser focuses it.
   - `scripts/test-js.sh` runs the node tests of the pure JavaScript (`scripts/js-tests/`); the
     test workflow runs it after the Go tests.
   - Computers: a ⋮ menu per computer (Link login…, Remove computer…) and per login (Unlink…).
4. **Polish:** accessibility pass (keyboard, TalkBack, 200 % zoom), payload check, concurrent
   answers by two parents. **Done (T24):**
   - Every answer of the web page (pages, redirects, errors, static files) carries a
     Content-Security-Policy that allows only the site's own files (`default-src 'self'` and so on,
     no inline script or style, `frame-ancestors 'none'`, `form-action 'self'`), `X-Frame-Options:
     DENY`, `X-Content-Type-Options: nosniff` and `Referrer-Policy: same-origin`. Not `no-referrer`:
     browsers then send `Origin: null` on form posts, which the foreign-origin check refuses. No page
     or dialog logs a CSP violation. Keep it so: no `style=` attributes and no inline scripts.
   - The rules form carries a `version`, a hash of the rules as stored when the page was made (no
     migration). A save with another or no version is refused with "Someone else changed Anna's
     rules meanwhile; your changes are shown, check and save again", the draft kept and the current
     version in it, so the next save goes through. Check and save share one transaction. The
     settings forms have no such check: retention is one value (last save wins) and a push
     device's form touches only its own row.
   - Page errors (login, overview, computers) use `error-container`; push status uses `error-text`.
     A refused rules form marks each wrong field `aria-invalid` with `aria-describedby` to a message
     beside it (the day's windows through their fieldset); the picker marks its two fields invalid.
   - Pages name their icon (`<link rel="icon">` to the 192 px PNG), so there is no `/favicon.ico` 404.
   - Keyboard, 200 % zoom and axe-core 4.10 were run in Chrome on every page and dialog, light and
     dark: no axe violations, focus visible on every stop, dialogs trap and return the focus,
     Escape closes menus, dialogs and the picker. 200 % zoom of a 360 px phone (180 CSS px) cut
     text off the cards, fieldsets, tabs and navigation: those items may shrink now, the day
     summaries wrap and the statistics tables scroll in their own box. The history choice in
     Settings is a labelled group.
   - Payload (gzip per file, what a proxy sends): CSS 21.5 KB (Beer 16.5, ours 5.0), own JavaScript
     10.1 KB (+1.0 KB push.js on Settings), icon sprite 1.7 KB, favicon 9.5 KB. The server itself
     does not compress; the reverse proxy has to. Within the targets, nothing trimmed.
