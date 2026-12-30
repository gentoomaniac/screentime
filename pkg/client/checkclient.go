package client

import (
	"context"
	"encoding/json"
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
	line, err := askSocket(ctx, c.Socket, c.Timeout, "check "+username)
	if err != nil {
		return Verdict{}, err
	}
	switch {
	case line == "allow":
		return Verdict{Allowed: true}, nil
	case strings.HasPrefix(line, "deny "):
		return Verdict{Reason: strings.TrimPrefix(line, "deny ")}, nil
	default:
		return Verdict{}, fmt.Errorf("answer %q", line)
	}
}

// askSocket sends one request line and returns the answer line, within timeout in all.
func askSocket(ctx context.Context, socket string, timeout time.Duration, request string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return "", err
	}
	if _, err := io.WriteString(conn, request+"\n"); err != nil {
		return "", err
	}
	answer, err := io.ReadAll(io.LimitReader(conn, maxAnswerBytes))
	if err != nil {
		return "", err
	}
	line, complete := strings.CutSuffix(string(answer), "\n")
	if !complete {
		return "", fmt.Errorf("incomplete answer %.100q", answer)
	}
	return line, nil
}

// AskStatus asks the running client for a user's status. An empty username means the caller.
// Only root may name another user.
func AskStatus(ctx context.Context, socket, username string) (StatusReport, error) {
	request := "status"
	if username != "" {
		if !validUsername(username) {
			return StatusReport{}, fmt.Errorf("user name %q can't be asked", username)
		}
		request += " " + username
	}
	line, err := askSocket(ctx, socket, defaultAskTimeout, request)
	if err != nil {
		return StatusReport{}, err
	}
	if what, failed := strings.CutPrefix(line, "error "); failed {
		return StatusReport{}, errors.New(what)
	}
	var report StatusReport
	if err := json.Unmarshal([]byte(line), &report); err != nil {
		return StatusReport{}, fmt.Errorf("status answer: %w", err)
	}
	return report, nil
}

// AskRequest asks the running client to queue the caller's request for more time. span is one of
// 15, 30, 60, 120, 180 or day.
func AskRequest(ctx context.Context, socket, span, note string) error {
	line, err := askSocket(ctx, socket, defaultAskTimeout, strings.TrimSpace("request "+span+" "+note))
	if err != nil {
		return err
	}
	if what, failed := strings.CutPrefix(line, "error "); failed {
		return errors.New(what)
	}
	if line != "ok" {
		return fmt.Errorf("answer %q", line)
	}
	return nil
}

// ReportFor is what `status --json` prints: the running client's answer, or, if it can't be
// asked, the status worked out from the state file, which only root can read. An empty username
// means the caller, whose uid is self.
func ReportFor(ctx context.Context, socket, stateFile, username string, self uint32, lookup UIDLookup, now time.Time) (StatusReport, error) {
	report, askErr := AskStatus(ctx, socket, username)
	if askErr == nil {
		return report, nil
	}
	log.Warn().Err(askErr).Str("socket", socket).Msg("status socket unusable, using the state file")

	uid := self
	if username != "" {
		var found bool
		var err error
		uid, found, err = lookup(username)
		if err != nil {
			return StatusReport{}, err
		}
		if !found {
			return StatusReport{}, fmt.Errorf("unknown user %q", username)
		}
	}
	state, err := ReadState(stateFile)
	if err != nil {
		return StatusReport{}, fmt.Errorf("%w; and the client can't be asked: %w", err, askErr)
	}
	return state.Report(uid, now)
}
