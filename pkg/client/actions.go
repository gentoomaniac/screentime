package client

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
	"time"
)

// notifyTimeout bounds the helper that shows a desktop notification, so a user whose session bus
// hangs cannot hold up enforcement.
const notifyTimeout = 5 * time.Second

// Actions is everything the enforcer does to the outside world, behind one interface so tests
// can script it and a dry run can only log it.
type Actions interface {
	LockSession(ctx context.Context, id string) error
	TerminateSession(ctx context.Context, id string) error
	// NotifyDesktop shows a notification in the graphical session of uid.
	NotifyDesktop(ctx context.Context, uid uint32, title, body string, critical bool) error
	// WriteTTY writes a short message to a text console or SSH terminal, named as logind names it.
	WriteTTY(tty, message string) error
}

var _ Actions = (*SystemActions)(nil)

// SystemActions is Actions on the real machine: logind for locking and logging out, the user's
// own session bus for notifications, the terminal device for messages.
type SystemActions struct {
	*Logind
	// self is this binary, which shows the notification as the user (its notify subcommand).
	self       string
	lookupUser func(uid uint32) (name string, err error)
	run        func(ctx context.Context, env []string, name string, args ...string) error
}

// NewSystemActions acts through logind.
func NewSystemActions(logind *Logind) (*SystemActions, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find own binary: %w", err)
	}
	return &SystemActions{
		Logind: logind,
		self:   self,
		lookupUser: func(uid uint32) (string, error) {
			account, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
			if err != nil {
				return "", err
			}
			return account.Username, nil
		},
		run: runCommand,
	}, nil
}

// runCommand runs name in its own process group and kills the whole group when ctx ends, since
// runuser's child outlives a kill of runuser alone and could hold the output open forever.
// WaitDelay is the last resort if something still holds it.
func runCommand(ctx context.Context, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, output)
	}
	return nil
}

// NotifyDesktop runs this binary as the user, with the address of the user's session bus, so the
// notification comes from the user's own account and the root service never talks to a user bus.
func (s *SystemActions) NotifyDesktop(ctx context.Context, uid uint32, title, body string, critical bool) error {
	name, err := s.lookupUser(uid)
	if err != nil {
		return fmt.Errorf("look up uid %d: %w", uid, err)
	}
	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()

	env := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid),
		fmt.Sprintf("DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%d/bus", uid),
	}
	args := []string{"-u", name, "--", s.self, "notify", "--title=" + title, "--body=" + body}
	if critical {
		args = append(args, "--critical")
	}
	if err := s.run(ctx, env, "runuser", args...); err != nil {
		return fmt.Errorf("notify uid %d: %w", uid, err)
	}
	return nil
}

// WriteTTY writes message to the terminal.
func (s *SystemActions) WriteTTY(tty, message string) error {
	return writeTTY(tty, message)
}
