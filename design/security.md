# Security

Decided with the user on 2026-12-29.

## TLS between client and server

Always on, so a child on the same network can't fake the server's answers.

- By default the server makes its own certificate on first start. The client trusts it by its
  fingerprint, which the web page shows when a computer is added.
- If a certificate is configured (e.g. one from the user's own CA or DNS), clients check it the
  normal way.

## The login check socket

Decided with the user on 2026-12-30. The client's check socket (see [client.md](client.md)) is
open to every local user, because KDE's lock screen runs its PAM check as the child. The client
reads the caller's uid from the kernel (`SO_PEERCRED`): root may ask about anybody, everybody else
only about their own account. The answer (allowed, or why not) tells a user nothing they don't see
on their own screen, and it can't be used to ask about a sibling. If the client is down, a
non-root caller can't read the root-only state file and is allowed; we trust the children to some
extent, and the enforcer's re-lock covers the rest.

## Push

Web Push endpoints and keys (design/push.md) are stored in the database; `vapid.json` in the data
dir holds the private key of the server's push identity (mode 0600). Anyone who gets the key can
send notifications as the server, not read any. Subscriptions are only added behind the login and
the CSRF token, and only for `https://` endpoints, so the server never posts to a plain address. The server also never posts to an internal
address: the endpoint is refused if it is an IP literal of a loopback, private, link-local,
unspecified, multicast or carrier-grade NAT range, and the push's dialer refuses those ranges on
the address a name resolves to, at connect time (DNS rebinding). So a logged-in parent, or someone
holding the session, can't use the server to reach other machines on the home network.

## What we defend against, and what not

- The child has no way around the limits without admin rights: the client runs as root, state is
  root-only, logins are checked in PAM.
- Unplugging the network doesn't help: the client enforces on its own.
- A child with sudo can get around everything. We don't prevent that; we show it on the web page,
  like Microsoft Family Safety does. A secure setup means no sudo for the child.
- Booting from a USB stick or other physical access: out of scope.
