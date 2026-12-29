package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

const defaultAskTimeout = 3 * time.Second

// Message is what a denied user is told, e.g. through pam_exec's stdout.
func (v Verdict) Message() string {
	switch rules.Reason(v.Reason) {
	case rules.ReasonBudgetUsedUp:
		return "Screen time is used up for today."
	case rules.ReasonDeniedWindow, rules.ReasonOutsideAllowedWindow:
		return "Screen time is not allowed at this time of day."
	default:
		return "Screen time does not allow this login: " + v.Reason
	}
}

// LoginCheck is the PAM side of the login check: it asks the running client, and if that can't
// be reached decides from the state file by itself.
type LoginCheck struct {
	Socket    string
	StateFile string
	Lookup    UIDLookup
	Now       func() time.Time
	// Timeout bounds asking the socket.
	Timeout time.Duration
}

// NewLoginCheck is a LoginCheck on the real user database and clock.
func NewLoginCheck(socket, stateFile string) LoginCheck {
	return LoginCheck{Socket: socket, StateFile: stateFile, Lookup: SystemUIDLookup, Now: time.Now, Timeout: defaultAskTimeout}
}

// Check never fails: if nothing can be asked or read, or there is no user to ask about, it allows,
// because a broken check must not lock out the parents, root included. Only a user the stored
// answer names as managed, and who is out of time, is denied. It has no deadline of its own, as
// the caller has to bound all of the check.
func (c LoginCheck) Check(ctx context.Context, username string) Verdict {
	if username == "" {
		log.Error().Msg("login check without a user name (no argument and no PAM_USER), allowing")
		return Verdict{Allowed: true}
	}
	verdict, err := c.ask(ctx, username)
	if err == nil {
		return verdict
	}
	log.Warn().Err(err).Str("socket", c.Socket).Msg("login check socket unusable, using the state file")

	state, err := ReadState(c.StateFile)
	if errors.Is(err, fs.ErrPermission) {
		// Not root, as with the lock screen: the state is not ours to read, and the enforcer locks.
		log.Debug().Err(err).Msg("state file not readable, allowing the login")
		return Verdict{Allowed: true}
	}
	if err != nil {
		log.Error().Err(err).Str("state_file", c.StateFile).Msg("state file unusable, allowing the login")
		return Verdict{Allowed: true}
	}
	if len(state.Users) == 0 {
		log.Warn().Str("state_file", c.StateFile).Msg("state file missing or empty, allowing the login")
	}
	return decideLogin(state, c.Lookup, username, c.Now())
}

func (c LoginCheck) ask(ctx context.Context, username string) (Verdict, error) {
	if !validUsername(username) {
		return Verdict{}, fmt.Errorf("user name %q can't be asked", username)
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return Verdict{}, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return Verdict{}, err
	}
	if _, err := io.WriteString(conn, "check "+username+"\n"); err != nil {
		return Verdict{}, err
	}
	answer, err := io.ReadAll(io.LimitReader(conn, maxRequestBytes))
	if err != nil {
		return Verdict{}, err
	}
	line, complete := strings.CutSuffix(string(answer), "\n")
	switch {
	case !complete:
		return Verdict{}, fmt.Errorf("incomplete answer %q", answer)
	case line == "allow":
		return Verdict{Allowed: true}, nil
	case strings.HasPrefix(line, "deny "):
		return Verdict{Reason: strings.TrimPrefix(line, "deny ")}, nil
	default:
		return Verdict{}, fmt.Errorf("answer %q", line)
	}
}
