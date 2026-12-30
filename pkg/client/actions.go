package client

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

// notifyTimeout bounds the helper that shows a desktop notification, so a user whose session bus
// hangs cannot hold up enforcement.
const notifyTimeout = 5 * time.Second

// askNotifyTimeout bounds the helper of a notification with the "Ask for more time" action: it
// has to stay alive for the child to click, so it gets the time the click is waited for plus a
// margin, instead of notifyTimeout, which would kill it after 5 s and lose every click. It runs
// beside the enforcer, which never waits for it.
const askNotifyTimeout = askActionWait + 5*time.Second

// Notice is a desktop notification.
type Notice struct {
	Title, Body string
	// Critical stays on screen until dismissed.
	Critical bool
	// AskForTime adds the action "Ask for more time", which makes a request for 30 minutes.
	AskForTime bool
}

// Actions is everything the enforcer does to the outside world, behind one interface so tests
// can script it and a dry run can only log it.
type Actions interface {
	LockSession(ctx context.Context, id string) error
	TerminateSession(ctx context.Context, id string) error
	// NotifyDesktop shows a notification in the graphical session of uid.
	NotifyDesktop(ctx context.Context, uid uint32, notice Notice) error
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
	// background holds the helpers of notifications with an action, which outlive the call.
	background sync.WaitGroup
}

// Wait returns once the helpers of notifications with an action have ended. They end on their own
// timeout, or at once when the context they were started with ends, so call it after that.
func (s *SystemActions) Wait() { s.background.Wait() }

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
// A notice with an action is left running beside the caller for as long as the click is awaited;
// its failure is only logged then.
func (s *SystemActions) NotifyDesktop(ctx context.Context, uid uint32, notice Notice) error {
	name, err := s.lookupUser(uid)
	if err != nil {
		return fmt.Errorf("look up uid %d: %w", uid, err)
	}
	env := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid),
		fmt.Sprintf("DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%d/bus", uid),
	}
	args := []string{"-u", name, "--", s.self, "notify", "--title=" + notice.Title, "--body=" + notice.Body}
	if notice.Critical {
		args = append(args, "--critical")
	}
	if notice.AskForTime {
		args = append(args, "--ask-for-time")
		s.background.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, askNotifyTimeout)
			defer cancel()
			if err := s.run(ctx, env, "runuser", args...); err != nil {
				log.Warn().Err(err).Uint32("uid", uid).Msg("desktop notification with an action failed")
			}
		})
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	if err := s.run(ctx, env, "runuser", args...); err != nil {
		return fmt.Errorf("notify uid %d: %w", uid, err)
	}
	return nil
}

// WriteTTY writes message to the terminal.
func (s *SystemActions) WriteTTY(tty, message string) error {
	return writeTTY(tty, message)
}
