# Push notifications

Asked for by the user on 2026-12-30; to be built after statistics (T17).

The parents' web page becomes an installable web app (PWA: manifest, icons, a service worker)
that receives Web Push, so a parent's phone gets e.g. "Anna asks for 1 hour: finishing homework"
with a tap opening the request.

- **Web Push** with VAPID keys made by the server on first start (in the data dir). Each browser
  that turns notifications on stores a subscription on the server (a settings page lists them,
  with remove). Sent with a small Go Web Push library.
- **What is pushed:** a new time request (first); later possibly use after the time was up, or a
  computer that stopped reporting. Choosable per subscription.
- **Requirements, to put in the docs:**
  - Browsers allow service workers and push only on a trusted HTTPS origin. The self-signed
    certificate pinned by the clients is not enough for a phone: either a real certificate
    (e.g. through the user's reverse proxy) or the server's certificate installed as trusted on
    each phone.
  - The server needs outbound internet: the push goes through the browser vendor's push service
    (Google, Apple, Mozilla). Nothing has to reach in.
  - iPhone: push only for a web app added to the home screen (iOS 16.4 or later).
  - Opening the page from a push away from home still needs the VPN or reverse proxy.
