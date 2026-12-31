# Installing screentime

Just the steps for a child's computer, PAM included: [client-setup.md](client-setup.md).

The packages ([Arch](../packaging/arch/PKGBUILD), [Gentoo](../packaging/gentoo/app-admin/screentime/))
install both programs, the systemd units, the `screentime-server` user and the `screentime` group.
From a plain build, install them by hand: the binaries to `/usr/bin`, `packaging/systemd/*.service`
to `/usr/lib/systemd/system/`, `screentime.sysusers` to `/usr/lib/sysusers.d/screentime.conf`, then
`systemd-sysusers` and `systemctl daemon-reload`.

The server runs on one always-on machine, the client on every computer with a managed child
(the server's machine too, if a child uses it). Systemd is required.

## Server

1. Install the package and start the server: `systemctl enable --now screentime-server`.
   It listens on `:8443` with HTTPS and makes a self-signed certificate on first start. Options
   (`SCREENTIME_LISTEN`, `SCREENTIME_TIME_ZONE`, ...) go into `/etc/screentime/server.env`, see
   `examples/server.env` in the package's documentation directory (`/usr/share/doc/screentime`, on Gentoo `screentime-<version>`); restart after a change.
2. The admin commands open the database, which belongs to the service's user, so run them as
   that user (the service may keep running):

   ```
   runuser -u screentime-server -- screentime-server --data-dir=/var/lib/screentime-server <command>
   ```

   (`SCREENTIME_DATA_DIR` is the same as `--data-dir`. Below, `server` stands for this whole
   prefix.)
3. `server set-password` asks twice for the master password of the web page (at least 8
   characters; `--stdin` reads one line). Until it is set, the web page says so and nothing else.
4. `server add-child <name>` (120 minutes a day to start; the web page changes the rules).
5. `server add-computer <name>` prints the computer's **token (shown only once)** and the
   certificate fingerprint. Both go into the client's config.
6. The time zone of the rules and of the budget reset is `SCREENTIME_TIME_ZONE=Europe/Berlin`
   (or `serve --time-zone`, an IANA name); without it the machine's zone is used.
7. Certificate: by default self-signed, trusted by the clients through the fingerprint. For
   other names or addresses than the host name, set `SCREENTIME_TLS_NAME=name1,10.0.0.5` (before
   `add-computer`: the fingerprint belongs to the certificate that is made first). To use your
   own certificate (your CA, Let's Encrypt), set `SCREENTIME_TLS_CERT` and `SCREENTIME_TLS_KEY`,
   make them readable by `screentime-server`, and leave `fingerprint` out of the client configs:
   clients then check it the normal way.

Open `https://<server>:8443/` in a browser (the browser warns about the self-signed certificate;
compare its fingerprint with the one printed).

Access from outside the home network is not built in. Put your own reverse proxy with TLS in
front (then `SCREENTIME_LISTEN=127.0.0.1:8443` and `SCREENTIME_TRUSTED_PROXIES=127.0.0.1`, so
the login rate limit sees each client: see the notes on a reverse proxy in the Docker section),
or reach it over a VPN. Don't forward the port to the internet as it is.

## Server as a Docker container

The image `ghcr.io/gentoomaniac/screentime-server` (linux amd64 and arm64) runs the server
without systemd. Tags are the release without the `v`: `0.1.1`, `0.1` and `latest`. (After the
first push, the package may need its visibility set to public once, by hand, in the GitHub
package settings.) It is built from the [Dockerfile](../Dockerfile) on a distroless base: the
binary is `/usr/bin/screentime-server`, the command is `serve`, it runs as uid and gid 65532
(`nonroot`) and keeps everything in the volume `/data` (`SCREENTIME_DATA_DIR`). Besides `/data` it
writes nothing, so it runs with a read-only root file system, `--cap-drop ALL` and
`no-new-privileges`. It listens on `:8443` with HTTPS, like the package.

```
docker run -d --name screentime-server --restart unless-stopped \
  -p 8443:8443 -v screentime-data:/data \
  -e TZ=Europe/Berlin -e SCREENTIME_TLS_NAME=screentime.home.example,192.168.1.10 \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  ghcr.io/gentoomaniac/screentime-server:latest
```

[packaging/docker/compose.yaml](../packaging/docker/compose.yaml) is the same as a Compose file.

- **Names before the first start.** The self-signed certificate is made on first start and
  only contains the container's host name (a random id) and `SCREENTIME_TLS_NAME`, so set that
  first; changing it later means deleting `tls-cert.pem` and `tls-key.pem` in the volume and adding
  the clients again with the new fingerprint.
- **Admin commands** run in the same container, with the same environment and user, so they need
  no flags:

  ```
  docker exec -it screentime-server screentime-server set-password
  docker exec screentime-server screentime-server add-child Anna
  docker exec screentime-server screentime-server add-computer laptop
  ```

  `add-computer` prints the token and the certificate fingerprint for the client config.
- **Backup.** The volume holds the database, the certificate and key (the fingerprint the
  clients pin) and `vapid.json` (the push key). Back up all of it; a lost certificate means
  new fingerprints on every client.
- **Time zone.** Required: set `TZ` or `SCREENTIME_TIME_ZONE` to an IANA name. The image has
  the zone database but no default zone, and the server won't start without one.
- **Reverse proxy.** Without a published port, a proxy (Traefik, Caddy, nginx) on the same
  network passes requests to `https://screentime-server:8443`; it has to accept the
  self-signed certificate of the server (a skipped verification, or the certificate in its trust
  store). A proxy with a real certificate is also what a phone needs for notifications. Clients
  that connect through such a proxy leave `fingerprint` out of their config, so they check the
  proxy's certificate against the system's CAs; the fingerprint `add-computer` prints is the
  self-signed certificate behind the proxy and is of no use to them.
- **Rate limit behind a proxy.** The login limit (5 wrong passwords in 15 minutes) counts per
  client address. Behind a proxy that is the proxy's address for everybody, so one child's
  wrong guesses lock the parents out too. Set `SCREENTIME_TRUSTED_PROXIES` to the proxy's own
  address and the server uses the client address from the proxy's `X-Forwarded-For` header
  instead. List only the proxy: whoever connects from a listed address can name any client
  address, and so guess passwords without limit. In Docker, give the proxy a fixed address on
  the shared network (compose `ipv4_address` in a network with an `ipam` subnet) and trust
  only that `/32`. Don't trust a whole range, and never one that holds the Docker gateway
  (such as `172.18.0.1`): with a published port, Docker's own relay (`docker-proxy`) hands
  some direct connections to the server with the gateway as the sender. If you do trust a
  range, drop `ports:` so nothing but the proxy can reach the server. Docker also hands out
  `192.168.x.x` networks, so the range is not always `172.16.0.0/12`.

## Notifications on a phone (optional)

The web page can be installed as an app and tell you when a child asks for more time: "Anna
asks for 1 hour: homework". What it needs:

- **A trusted https address.** Browsers allow push only on one. The self-signed certificate is
  enough for the clients, but not for a phone: use a real certificate (your reverse proxy with
  Let's Encrypt, for instance), or install the server's certificate
  (`/var/lib/screentime-server/tls-cert.pem`) as a trusted certificate on the phone.
- **Outbound internet on the server.** The notification goes through the browser maker's push
  service (Google, Apple or Mozilla). Nothing has to reach the server from outside, but a tap on
  a notification away from home opens the page, which needs your VPN or reverse proxy.
- **The browser:** Android with Chrome or Firefox works from the browser or installed. An
  iPhone needs iOS 16.4 or later and the page added to the home screen first (Safari, Share,
  "Add to Home Screen"), then opened from there.

To turn it on, open the web page at its trusted address on the phone, log in, go to Settings,
and press "Turn on notifications on this device" under "Notifications on this device". Allow
the permission, then press "Send a test". Each device is listed there: rename it, untick "Time
requests", or remove it. The server keeps its push key in `vapid.json` in the data directory;
keep it with the database, as a new key means turning notifications on again on every device.
`SCREENTIME_PUSH_CONTACT` (see `server.env`) is the contact the push services may use.

## Client, on each computer

1. Install the package. The service waits for its config: nothing is polled and nobody
   is limited until it exists.
2. Write `/etc/screentime/client.toml` from `examples/client.toml` there:
   the server's URL, the token and the fingerprint of `add-computer`. Mode `0600`, owner root
   (the client warns about a file others can read).
3. `systemctl enable --now screentime-client`, then `screentime-client status` and
   `journalctl -u screentime-client` show whether it polls.
4. Link each child's login on this computer to the child: on the web page, or
   `server link-login <child> <computer> <uid>` (`id -u <login>` gives the uid). Until a
   login is linked it is not limited.
5. Put each managed child's account into the group the PAM check uses:
   `usermod -aG screentime <login>` (the package made the group). The child logs in again
   for it to count.
6. PAM: follow [pam.md](pam.md). Without it the client still counts, warns and locks, but a
   child out of time can log in again at the login screen.
7. Optional, on a KDE Plasma 6 desktop: the package installs the panel applet. The child (or you,
   in their session) right-clicks the panel or desktop, chooses "Add Widgets", and looks for
   "Screen Time". The applet shows the time left like a clock face, the week's rules on a click,
   and a "Request more time" button. It runs `/usr/bin/screentime-client status --json` as the
   child and asks the running client service, so that must be up.

## A first test

Use a test account, not your own, and do it on a machine where you can reach a root shell.

1. `useradd -m screentimetest`, add it as a child (`add-child`), link its uid, and give it
   a few minutes on the web page.
2. A computer you add starts in **test mode**: the client connects and counts, but locks, logs
   out, notifies and refuses nothing, and the computer's page (**Computers →** its name) lists
   under **Activity** what it would have done. Log in as the test account (another VT is enough),
   wait for the time to run out, and look at the list ("Would lock ...", "Would log ... out").
   (To try the client by hand instead, stop the service and run `screentime-client run
   --dry-run`: it stays in test mode whatever the server says.)
3. On the computer's page press **Arm…** and confirm. Within 30 seconds the page says **Armed**.
   Repeat for real: the warning, the lock, the logout after the grace period. **Back to test
   mode…** undoes it.
4. Only then add the PAM lines, test them with `pamtester` as docs/pam.md says, and last add the
   real children to the group.

## Known limits

- A child with `sudo` (or the root password) can get around everything. The web page shows
  logins with admin rights; a safe setup gives the child none.
- There is no kiosk or app limit: only whole sessions are counted and ended. A child can do
  things without a session (a running `tmux`, a service) that are not counted.
- Logins over SSH without a terminal can't be warned, but are ended and checked.
- Physical access (a boot stick) is out of scope.

## Uninstall

Order matters: with the package gone, the PAM line fails for every child, and so does their login.

1. Remove the two lines from every file in `/etc/pam.d/` (`sddm`, `kde*`, `login`, `sshd`), as in
   [pam.md](pam.md), and check a login from a second shell.
2. `systemctl disable --now screentime-client` (and `screentime-server`).
3. Remove the package.
4. Optional: delete `/var/lib/screentime`, `/var/lib/screentime-server` (the database), `/etc/screentime`,
   the `screentime` group and the `screentime-server` user.
