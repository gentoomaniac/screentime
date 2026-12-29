# Server

Decided with the user on 2026-12-29.

One Go program on the home server: SQLite for storage, plain server-rendered HTML for the
parents, and the Connect API for the clients.

## Web page in v1

- Each child's time used and left today, and the computers they are on right now.
- Add minutes for today.
- Lock now / log out now.
- Edit a child's budget per weekday, reset time, and allowed and denied windows.
- Add computers (shows the token and certificate fingerprint) and link logins to children.
- A warning next to a computer where the child has admin rights: "can get around the limits".

## Login

One master password for v1. Separate parent accounts and Google login later (the Trello/Lane
project already has both; ask there when we get to it).

## Network

Home network only. Access from outside is up to the user: their own reverse proxy with TLS, or a
VPN. The docs say so.

## Model

Stored in SQLite (`pkg/store`, schema migrations in code, version in `PRAGMA user_version`).

- **Child:** name, reset minute, budget per weekday, allowed and denied windows per weekday,
  warning minutes (default 10 and 2), grace minutes (default 10). A new child gets 120 minutes
  every day, reset at 00:00 and no windows.
- **Computer:** name and the SHA-256 of its token (32 random bytes, shown once, base64url).
- **Login:** a uid on a computer, linked to a child; optionally an own budget per weekday, in
  which case it doesn't count toward the child's shared budget (windows and reset still come from
  the child). It also holds the admin flag and when the client last reported it.
- **Usage:** per login and budget day, the total minutes; a lower report never replaces a higher.
- **Extra minutes:** per child and budget day. They add to the **shared budget only**: a login
  with an own budget doesn't get them in v1.
- **Pending commands:** one row per login of the child when a command is made; the row is deleted
  when handed out to that login's computer, in the same transaction as the Poll answer.

## Running

`screentime-server serve` (`--listen`, `--data-dir`, `--time-zone`, `--tls-cert`/`--tls-key`,
`--tls-name`) serves the Connect API over HTTPS. Until the web page exists, `add-computer`,
`add-child`, `link-login` and `list` set things up. Without a configured certificate the server
makes a self-signed one in the data dir on first start (guarded by a file lock, so `serve` and
`add-computer` can start together); `add-computer` makes it too if it is missing, so the
fingerprint it prints is the one `serve` uses. `--tls-name` only matters when the certificate is
first made: to change the names, delete the certificate and key and add the clients again with the
new fingerprint. The time zone defaults to the machine's
and must have an IANA name.
