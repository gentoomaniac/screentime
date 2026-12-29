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
