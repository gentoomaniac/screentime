# PAM login check

Setup for the login check described in [design/client.md](../design/client.md). With it, a child
who is out of time can't log in at the display manager, a text console or over SSH. The running
client (`screentime-client run`) answers on `/run/screentime/check.sock`; PAM asks it through
`pam_exec` and the `screentime-client check` command.

Read all of this, in particular "Before you edit", before changing a PAM file: a mistake in a
PAM stack can lock everybody out of the machine, root included. That is why every check line is
guarded by a group, below.

## The `screentime` group

`pam_exec` reports a failed check the same way whether the command denied the login, is missing,
crashed or hung: `PAM_SYSTEM_ERR`, and with `required` the login fails. So a broken or removed
`screentime-client` would lock out everybody the line applies to, root included, and `check` can't
help, as it isn't running. Only a skip in front of the line protects root and the parents.

Hence the children's accounts go into a group called `screentime`, and each check line comes
behind a `pam_succeed_if.so` line that skips it for everybody not in the group (see below). Root and
every user outside the group never run the check, so a missing or broken binary can only affect
the children. Adding a child to the group is a setup step:

```
groupadd screentime                  # once
usermod -aG screentime <child>       # for each managed child
```

A user the server doesn't manage is allowed anyway, so the group is a second, local filter, not
a second list of rules: put a child in the group when you add them in the web page.

## How it decides

- `check <user>` exits 0 to allow and 1 to deny. The reason goes to stderr, e.g. "Screen time is
  used up for today.", so `pam_exec` can show it with its `stdout` option.
- The answer is what `screentime-client status` shows: a managed user with no time left, or
  outside an allowed window, or inside a denied window, is denied. Unmanaged users, users the
  client doesn't know and all system accounts are allowed. A parent's unlock (grant) or extra
  minutes count as soon as the client has them.
- The socket is open to every local user (directory 0755, socket 0666), but the client asks the
  kernel who is calling: root may ask about anybody, everybody else only about their own account
  (`error not allowed`, logged as a warning, for another name). That only tells a user what the
  screen already shows them. `pam_exec` runs as root in `sddm`, `login` and `sshd`, and as the
  child in the lock screen.
- If the socket can't be reached (the client is stopped or still starting), `check` decides from
  `/var/lib/screentime/state.json` by itself, with the same rules and the answer stored by the last
  poll, so a login is checked while the server is down and even while the client is not running.
  Only root can read that file.
- **Fail closed, but only where we know.** A managed user the stored answer says is out of time is
  denied even if the client is down. Everything else is allowed: an unknown user, no state file,
  a corrupt one (logged at error level), one that the caller may not read (a non-root caller such
  as the lock screen, with the client down), and a PAM line that passes no user at all (no
  argument and no `PAM_USER`, logged at error level). So a broken installation never locks anybody
  out, root included. Run `screentime-client check <user> -v` to see the log.
- **Test mode** (a computer's default until the parents press Arm on its page): `check` always
  allows. The running client logs "login check: test mode, would deny" with the user and the
  reason as fields (a `check` that falls back to the state file logs the same line itself).
  Everything above is how an *armed* computer decides, and is unchanged. The mode is the server's
  choice, kept in the root-only state file; a state file from before test mode that holds answers
  counts as armed.
- A child who is locked out is unlocked again within one poll (30 s by default) after a parent
  gives an unlock or extra minutes, with nothing to do on the machine.
- Don't lock the account itself (`passwd -l`, `usermod -L`, an expired password): that breaks
  key-based SSH and the parent's own tools, and would not come back by itself.

## The lines

Install the binary first (`/usr/bin/screentime-client`, readable and executable by root) and start
the client and create the group, then add these two lines per service, in the **account** stack
(the lock screen differs, see below), after the line that includes or calls `pam_unix` (so a wrong
password or a locked account is reported as that first):

```
account    [success=1 auth_err=ignore default=1]    pam_succeed_if.so quiet user notingroup screentime
account    required                      pam_exec.so quiet stdout /usr/bin/screentime-client check
```

The first line is the guard. For a user who is not in the group `pam_succeed_if` succeeds, and
`success=1` skips the next line. For a member the condition is false and it returns `PAM_AUTH_ERR`
(in both the account and the auth phase: the module runs the same code for them, see
`evaluate_notingroup` and `pam_sm_acct_mgmt` in `modules/pam_succeed_if/pam_succeed_if.c` of
Linux-PAM 1.7.2, checked here); `auth_err=ignore` turns just that into nothing, and the check runs.
Any other result, an error of the module (`PAM_SERVICE_ERR`, `PAM_BUF_ERR`) or an unknown user
(`PAM_USER_UNKNOWN`), is `default=1`: skip the check. So a broken guard **fails open**: the child
is then not checked, and root and the parents never run the check, as that is the point.
The two lines must stay together, in this order.
`quiet` keeps `pam_exec` from adding its own "failed to execute" message, `stdout` shows ours.
`required` means the other modules still run, but the login fails. The check logs to syslog (tag
`screentime-check`) and writes nothing to the login prompt but the reason of a denial.

Where it goes, per service (all files in `/etc/pam.d/`):

| Service | Used by | Gentoo | Arch |
|---|---|---|---|
| `sddm` | the graphical login | `account substack system-login`, add the line below it | `account include system-login`, add the line below it |
| `sddm-autologin` | SDDM auto login, only if you use it | `account` lines, add below | same |
| `kde`, `kde-fingerprint`, `kde-smartcard` | the lock screen | **`auth` stack**, see below | same |
| `login` | text console | `account include system-local-login`, add the line below | same |
| `sshd` | SSH, also key logins (PAM's account phase runs for those too, `UsePAM yes`) | `account include system-remote-login`, add below | same |

The Gentoo column is read from this machine's `/etc/pam.d`; the Arch column is from the stock
Arch files as remembered and not checked here, so look at your own file first.

The files hold `include` or `substack` lines for the shared `system-login` / `system-local-login` /
`system-remote-login`, which on both distributions contain `pam_unix` in their account part. A line
below the `account include ...` line runs after them. Don't put the line into the shared files:
they also serve `su`, `sudo` and other tools, and `systemd-user`, where a denial would stop the
child's user manager from starting. Keep it out of `systemd-user`, `sudo`, `su` and `crond`.

On Gentoo, `sddm` looks like this afterwards (Arch is the same with `include` for `substack`):

```
account     substack    system-login
account     [success=1 auth_err=ignore default=1]    pam_succeed_if.so quiet user notingroup screentime
account     required    pam_exec.so quiet stdout /usr/bin/screentime-client check
```

An `/etc/pam.d/` file that a package update replaced must be edited again; a config-protect merge
(`dispatch-conf`, `etc-update`, `pacdiff`) keeps your line if you accept it as a merge, not as a
replacement.

### The lock screen (KDE)

KDE's lock screen (kscreenlocker, services `kde`, `kde-fingerprint`, `kde-smartcard`) **does not run
the account phase**. This was checked in the source of kscreenlocker 6.7.5 (the tarball in
`/var/cache/distfiles` on the Gentoo machine; 6.7.6 is installed):
`greeter/pamauthenticator.cpp` calls `pam_start`, `pam_authenticate` and `pam_setcred`, and
nothing calls `pam_acct_mgmt` anywhere in the tree. The `account include system-local-login` in
`/etc/pam.d/kde` is therefore never used for unlocking, and the check goes into the **auth** stack,
as the first `auth` line of `kde`, and of `kde-fingerprint` and `kde-smartcard` if the files exist
(they are used when a fingerprint reader or smart card is set up), guarded like the others:

```
auth       [success=1 auth_err=ignore default=1]    pam_succeed_if.so quiet user notingroup screentime
auth       required                      pam_exec.so quiet stdout /usr/bin/screentime-client check
```

The lock screen asks as the child: `kscreenlocker_greet` is an ordinary program (mode 0755, no
setuid) in the child's own session, so `pam_exec` runs the check as the child, with `PAM_USER` set
to the child's login name. That works because the socket is open and the client answers a caller
about their own account (see above). A denied check fails the unlock even with the right password.

Limits:

- If the client is not running, the child can't read the state file, so `check` allows. We trust
  the child that far; the client is a root service that restarts, and a stopped one needs root.
- The `pam_exec` line makes the child's own program ask. A child who can replace
  `kscreenlocker_greet` or `/etc/pam.d` is out of scope, as in
  [design/security.md](../design/security.md).
- Not verified at run time: no session was locked while writing this, and only kscreenlocker 6.7.5
  was read. The enforcer's re-locking (a managed user's desktop session is locked again within one
  second whenever the user is not allowed, see [design/client.md](../design/client.md)) covers the
  lock screen even without the hook; the hook only stops the unlock itself.

Other desktops and lock screens (`swaylock`, `gdm-password`, `xscreensaver`, ...) are not
covered by this document; the same two questions apply: does it run the account phase, and who
does the hook run as.

## Before you edit

1. Open a **root shell on a text console and a second one over SSH** and leave them open until the
   end. An open session is not checked again, so they keep working if the stack breaks.
2. Make a copy of each file you change (`cp /etc/pam.d/sddm /etc/pam.d/sddm.orig`).
3. Check the client works at all: `systemctl status screentime-client`, `screentime-client
   status`, `screentime-client check <child> -v; echo $?`.
4. Test the line on its own, as below, before it goes into a real service.

## How to test with pamtester

`pamtester` (`emerge sys-auth/pamtester`, `pacman -S pamtester`) runs one service's stack without
a login. Make a service of your own, so no real service is touched. As root:

```
cat > /etc/pam.d/screentime-test <<'EOF'
account [success=1 auth_err=ignore default=1] pam_succeed_if.so quiet user notingroup screentime
account required pam_exec.so quiet stdout /usr/bin/screentime-client check
EOF
pamtester -v screentime-test <child> acct_mgmt
echo $?
```

`pamtester` prints `pamtester: account management done` (from memory; `successfully authenticated`
is what the `authenticate` operation prints, the lock screen's phase) and exits 0 when the stack
allows, and prints `pamtester: ... Permission denied` or another error and exits 1 otherwise.
Go by the exit code. The account phase asks no password, so nothing can be locked by this.
Run it for a child in the group with time left (must succeed), out of time (must fail and print the
reason), for a child not in the group and for root (both must succeed without running the
check: stop the client and rename the binary to see it), and again with the client stopped
(`systemctl stop screentime-client`: the answer for a child must not change). For the lock
screen's phase use `authenticate` with the `auth` lines in a file of their own. Remove the file
afterwards.
Then add the line to the real service and test it by really logging in on a text console, as a
parent first and then as the child, while the root shells stay open.

## How to back out

From the root shell that is still open: restore the copy (`cp /etc/pam.d/sddm.orig
/etc/pam.d/sddm`) or delete the line, then log in again to check. If every shell is gone: boot
with `init=/bin/sh` (or a rescue stick), mount the root file system read-write and do the same.
A removed `/usr/bin/screentime-client` makes `pam_exec` fail, and with `required` that denies
every login of the users in the `screentime` group (the guard keeps root and everybody else out of
it), so uninstall the lines before the package.
