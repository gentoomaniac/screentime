# Security

Decided with the user on 2026-12-29.

## TLS between client and server

Always on, so a child on the same network can't fake the server's answers.

- By default the server makes its own certificate on first start. The client trusts it by its
  fingerprint, which the web page shows when a computer is added.
- If a certificate is configured (e.g. one from the user's own CA or DNS), clients check it the
  normal way.

## What we defend against, and what not

- The child has no way around the limits without admin rights: the client runs as root, state is
  root-only, logins are checked in PAM.
- Unplugging the network doesn't help: the client enforces on its own.
- A child with sudo can get around everything. We don't prevent that; we show it on the web page,
  like Microsoft Family Safety does. A secure setup means no sudo for the child.
- Booting from a USB stick or other physical access: out of scope.
