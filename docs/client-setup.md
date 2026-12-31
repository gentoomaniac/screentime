# Client setup, short version

Run everything as root on the child's computer, except `makepkg`. The long explanations are in
[install.md](install.md) and [pam.md](pam.md); this is only the steps.

## 1. Install

- **Gentoo:** copy `packaging/gentoo/acct-group/`, `packaging/gentoo/acct-user/` and
  `packaging/gentoo/app-admin/screentime/` into your local overlay (keep the category folders),
  rename the app-admin ebuild to the release you want (`screentime-0.3.0.ebuild`), then:

  ```
  ebuild screentime-0.3.0.ebuild manifest
  emerge -av app-admin/screentime   # accept ~amd64 if asked
  ```

- **Arch:** as a normal user, in `packaging/arch/`, set `pkgver=0.3.0` in `PKGBUILD`, then
  `makepkg -si` (it asks for the root password to install).

The package brings the client, its systemd unit, the `screentime` group and the Plasma applet.

## 2. Connect it to the server

On the parents' page: **Computers → Add a computer**. Copy the token and the certificate
fingerprint it shows (the token is shown only now).

```
mkdir -p /etc/screentime
cat > /etc/screentime/client.toml <<'EOF'
server = "https://home-server.lan:8443"
token = "PASTE-THE-TOKEN"
fingerprint = "PASTE-THE-FINGERPRINT"   # delete this line only behind a proxy with a real certificate
EOF
chmod 600 /etc/screentime/client.toml
systemctl enable --now screentime-client
journalctl -u screentime-client -n 20   # no "unusable config" and no poll errors
```

On the Computers page the computer now shows "last report …" instead of "Not reported yet".

## 3. Link the child

1. `id -u anna` gives the child's uid.
2. On the parents' page: **Computers → ⋮ → Link login…**, the uid and the child.
3. `usermod -aG screentime anna`. The child logs out and in again.

From now on the time counts. A computer you add starts in **test mode**: it connects and behaves
normally, but nothing is locked, logged out, shown or refused; the computer's page lists what it
would have done (step 6). Steps 4 and 5 will stop a child who is out of time from logging in
again once the computer is armed.

## 4. Keep a way back in

Before you touch PAM, open **two root shells** (a text console and SSH) and keep them open until
step 6 is done. If a login breaks, `cp /etc/pam.d/<file>.orig /etc/pam.d/<file>` from one of them.
If every shell is gone: boot with `init=/bin/sh` or a rescue stick and restore the `.orig` files.

## 5. Add the login check

Copy and paste as one block. It makes a `.orig` copy of each file, adds the two lines once and
skips files that are missing:

```
G='[success=1 auth_err=ignore default=1] pam_succeed_if.so quiet user notingroup screentime'
C='required pam_exec.so quiet stdout /usr/bin/screentime-client check'
cd /etc/pam.d
# Graphical login, text console, SSH: after the account line of the shared stack.
for f in sddm sddm-autologin login sshd; do
  [ -f "$f" ] || continue
  grep -q screentime-client "$f" && continue
  cp -p "$f" "$f.orig"
  sed -i -E "/^account\s+(include|substack)\s+system-(local-|remote-)?login/a account $G\naccount $C" "$f"
  grep -q screentime-client "$f" || echo "NOT CHANGED: $f, edit it by hand (pam.md)"
done
# KDE lock screen: it runs no account phase, so the check is the first auth line.
for f in kde kde-fingerprint kde-smartcard; do
  [ -f "$f" ] || continue
  grep -q screentime-client "$f" && continue
  cp -p "$f" "$f.orig"
  sed -i -E "0,/^auth/{/^auth/i auth $G\nauth $C
}" "$f"
  grep -q screentime-client "$f" || echo "NOT CHANGED: $f, edit it by hand (pam.md)"
done
grep -cE 'notingroup screentime|screentime-client check' sddm sddm-autologin login sshd kde kde-fingerprint kde-smartcard 2>/dev/null
# each file listed: 2
```

The first line of each pair skips everyone outside the `screentime` group, so root and the parents
are never checked, even if the client is broken or missing.

Never add the lines to `system-login`, `system-local-login`, `su`, `sudo`, `crond` or
`systemd-user`. To try the lines before a real login, see pamtester in [pam.md](pam.md).

## 6. Test run, then arm

First in test mode, where nothing can go wrong for the child:

1. Set today's budget of the child to 0 (**Rules** tab, Save rules). Within 30 seconds the
   computer's page (**Computers →** its name) lists, under **Activity**, what it would do: "Would
   lock Anna's session · time used up", the notices, "Would refuse Anna's login". In test mode
   `screentime-client check anna -v` says allow, and logs "would deny".
2. Happy with it? Set the budget back (**Save rules**), then on the computer's page press
   **Arm…** and confirm. From the computer's next check-in (within 30 seconds) the page says
   **Armed**; until then it says "Arming requested". **Back to test mode…** undoes it the same way.

Now the real test, in one of the root shells:

```
screentime-client check anna -v; echo $?    # 0 = may log in now, 1 = not allowed now
```

Then really log in, on a text console (Ctrl+Alt+F2): first as a parent (must work), then as the
child. Then set today's budget of the child to 0 (**Rules** tab, Save rules), log out and try
again: the login must be refused with "Screen time is used up for today." Set the budget back to
what it was (**Save rules**): within 30 seconds the child can log in again.

Now you may close the root shells.

## Later

- **A package update replaced a file in `/etc/pam.d/`:** run step 5 again. It adds nothing to a
  file that still has the lines.
- **Removing screentime:** first restore the `.orig` files (or delete the two lines) and check a
  login from a second shell, *then* remove the package. The other way round, the children can't
  log in at all.
- **Plasma applet:** right-click the panel → Add Widgets → "Screen Time".
