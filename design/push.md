# Push notifications

Asked for by the user on 2026-12-30; built in T18.

The parents' web page is an installable web app (PWA) that receives Web Push, so a parent's
phone gets e.g. "Anna asks for 1 hour: finishing homework" with a tap opening the request.

## The app

- `/manifest.webmanifest`: name "Screen Time", `start_url` `/`, `display` standalone, theme
  colour from the logo. Icons 192 and 512 px, and a maskable 512 px one, are PNGs rendered from
  `assets/logo/logo-framed.svg` by `scripts/make-web-icons.sh` and committed
  (`pkg/server/static/`). The layout links the manifest and an `apple-touch-icon` (iOS).
- `/sw.js`, the service worker, is served from the root so its scope is the whole site. It
  handles `push` (shows the notification: title, body, a tag per request, so a repeat replaces
  it) and `notificationclick` (opens or focuses the URL of the payload, if it is on this server).
  **It caches nothing and has no `fetch` handler**: the pages hold live data, so the browser
  always asks the server, and the app doesn't work offline.
- The files are embedded (`embed`) and public: the browser fetches the manifest and the worker
  without the session, and they hold nothing private.

## Web Push

- **VAPID keys:** a P-256 pair made on first start and kept in the data dir as `vapid.json`
  (mode 0600, written atomically under a `vapid.lock` flock like the TLS certificate, so two
  processes starting together share one pair). Replacing it would unsubscribe every device, so
  a file that exists but has no keys is an error, not a reason to make new ones.
- **Library:** `github.com/SherClockHolmes/webpush-go` (v1.4.0) does the encryption (RFC 8291,
  `aes128gcm`) and the VAPID signature (RFC 8292). The push contact in the VAPID token is
  `SCREENTIME_PUSH_CONTACT` (an https URL or an e-mail address; the project's page by default).
- **Subscriptions** are in the table `push_subscriptions`: endpoint (unique), the two keys, a
  name (guessed from the User-Agent, e.g. "Chrome on Android", editable), when added, and
  `kinds`, a comma-separated list of what the device is told about. For now there is one kind,
  `requests` ("Time requests"), on by default; a new kind is a new constant and a label.
- **The settings page**, section "Notifications on this device": a button (shown by
  `/static/push.js` only where the browser can push) asks for permission, subscribes with the
  VAPID public key and posts the subscription to `/push/subscribe`. Below it the devices are
  listed with name, date, the kinds as checkboxes, and Remove, and a "Send a test" button
  pushes to every device. Everything but the first button works without JavaScript.
- **Security:** all push routes are behind the login; every POST carries the session's CSRF
  token (push.js sends it as the `csrf` form field, from a `<meta name="csrf">` tag) and the
  Origin check applies. The endpoint must be `https://` with a host and at most 1024 bytes, the
  keys must decode to a P-256 point and a 16 byte secret, and there are at most 20 devices (a
  browser renewing the keys of a known endpoint is no new device). The server POSTs to the
  endpoint a logged-in parent supplied, so it must not be a way into the home network (SSRF):
  an endpoint that is an IP literal of a loopback, private (RFC 1918, fc00::/7), link-local,
  unspecified, multicast or carrier-grade NAT (100.64/10) address is refused at subscribe, and the
  push's dialer checks the resolved address again when it connects (`net.Dialer.Control`), so a
  name that points inside, or answers differently later (DNS rebinding), fails too. Redirects
  are not followed. Devices are logged by id and name, never by endpoint.

## What is pushed

- **A new time request**, when Poll stores one that is new (`OfferRequest` says so: a repeated
  or replaced request, or one older than the retention, is not). Title "Anna asks for 1 hour",
  body the child's note, tag `request-<child>-<request>`, URL `/children/<id>?approve=<request>`,
  which opens the child's page with the approval form.
- The message is sent after the Poll transaction has committed, never inside it, through a queue
  of 16 and one worker (`Pusher`); if the queue is full the message is dropped with a warning,
  so a stuck push service can never hold up Poll. One message goes to all its devices at once,
  10 s each at most, with TTL 1 hour (an offline device gets a request that old as stale) and
  urgency high. A 404 or 410 from the push service means the browser dropped the subscription
  and deletes it; other errors are logged at warn.
- **The note is in the payload**, which Web Push encrypts end to end for the device: the push
  service (Google, Apple, Mozilla) sees that a push was sent and its size, not the words.
- Later possibly: use after the time was up, or a computer that stopped reporting; each as a
  new kind.

## Requirements (also in [docs/install.md](../docs/install.md))

- Browsers allow service workers and push only on a trusted HTTPS origin. The self-signed
  certificate pinned by the clients is not enough for a phone: either a real certificate
  (e.g. through the user's reverse proxy) or the server's certificate installed as trusted on
  each phone.
- The server needs outbound internet: the push goes through the browser vendor's push service.
  Nothing has to reach in.
- iPhone: push only for a web app added to the home screen, iOS 16.4 or later. Android Chrome
  and Firefox: from the browser, or installed.
- Opening the page from a push away from home still needs the VPN or reverse proxy.

## Not checked by tests

Tests use a local fake push service (decrypting the payload, verifying the VAPID token). What
only a real phone shows: that the push services accept the VAPID contact, that the
notification appears and a tap opens the request, and the install flows above.
