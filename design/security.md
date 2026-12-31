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

## Test mode

Decided with the user on 2026-12-31 (T27). A computer in test mode enforces nothing, so the question
is who can put it there.

- **Only the parents, on the server.** The mode is a column of the computer, changed behind the
  login and the CSRF token on the computer's page. The client takes it from the poll answer, which
  is protected by TLS and the computer's token like all of it, and keeps it in `state.json`
  (root-only). Nothing on the child's machine sets it: the check socket knows `check`, `status` and
  `request` and no command changes the mode, and the file is root's. A child with root can do
  anything anyway ("What we defend against").
- **Armed computers stay as they are.** The fail rules of the login check, see
  [docs/pam.md](../docs/pam.md), are unchanged: an unreachable client or unreadable or corrupt
  state file allows, a stored answer that names the user managed and out of time denies. Test mode
  only adds one more reason to allow, and only unless the stored mode says armed. A state file from
  before test mode that holds answers reads as armed, so an upgrade does not open anything.
  A corrupt state file is moved aside and starts empty, which has no managed user either way.
- **A lost poll** changes nothing: the client goes on with the mode it has, so arming takes
  effect at its next successful poll and going back to test mode too. The parents' page shows
  "armed" only once the client says it applies it.
- **A server rolled back** to an older database may show a computer in test mode that was armed
  since, and the next poll takes it there. That is the parents' own data going back, and the page
  shows the mode truthfully; it is why the log of events (also lost back to the backup) is not
  something to base enforcement on.
- **A server rolled back in software**, to 0.3 (before test mode): 0.3 refuses a database that the
  migration has changed, so this means restoring a backup from before it, as above. Its answers
  carry no mode, and a client keeps the mode it has: a computer in test mode stays in test mode, an
  armed one stays armed, and a client without a stored mode counts as armed (the server never
  could test). The 0.3 page can neither show nor change the mode, so a computer left in test mode
  stays so until the server is 0.4 again.
- **Fresh install:** test mode until the server first answers armed. Until its first answer a
  client has no limits at all, so it makes no difference.
- **Older clients** (before 0.4) don't know test mode and enforce whatever the page says. The page
  says so for a computer in test mode that polls without confirming a mode.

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
