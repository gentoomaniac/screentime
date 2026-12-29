package client

import (
	"bufio"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	unusableSocket = "login check socket unusable, using the state file"
	askTimeout     = 100 * time.Millisecond
)

// checkTest asks at noon; its socket path leads nowhere until a server is started there.
type checkTest struct {
	check LoginCheck
}

func newCheckTest(t *testing.T, stored *State, expectLogs ...string) *checkTest {
	t.Helper()
	captureLogs(t, expectLogs...)
	dir := shortTempDir(t)
	stateFile := filepath.Join(dir, "state.json")
	if stored != nil {
		if err := SaveState(stateFile, *stored); err != nil {
			t.Fatal(err)
		}
	}
	return &checkTest{check: LoginCheck{
		Socket:    filepath.Join(dir, "none.sock"),
		StateFile: stateFile,
		Lookup:    lookupTestUser,
		Now:       func() time.Time { return noon },
		Timeout:   askTimeout,
	}}
}

func (c *checkTest) want(t *testing.T, username string, wantAllowed bool, wantReason string) {
	t.Helper()
	got := c.check.Check(t.Context(), username)
	if got.Allowed != wantAllowed || got.Reason != wantReason {
		t.Errorf("check %s: %+v, want allowed %v with reason %q", username, got, wantAllowed, wantReason)
	}
}

func TestLoginCheckTakesTheRunningClientsAnswer(t *testing.T) {
	// The state file would deny, the running client says allow (a grant that arrived since).
	denying := statusState(map[string]int64{day: usedUpSeconds})
	c := newCheckTest(t, &denying)
	c.check.Socket = startCheckServer(t, statusState(map[string]int64{day: 630}), time.Second)
	c.want(t, "kid", true, "")

	c = newCheckTest(t, nil)
	c.check.Socket = startCheckServer(t, denying, time.Second)
	c.want(t, "kid", false, "budget_used_up")
}

func TestLoginCheckFallsBackToTheStateFile(t *testing.T) {
	denying := statusState(map[string]int64{day: usedUpSeconds})
	c := newCheckTest(t, &denying, unusableSocket, unusableSocket, unusableSocket)
	c.want(t, "kid", false, "budget_used_up")
	c.want(t, "parent", true, "")
	c.want(t, "ghost", true, "")
}

func TestLoginCheckFallbackHonoursAGrant(t *testing.T) {
	granted := statusState(map[string]int64{day: usedUpSeconds})
	granted.Users[1000].Answer.Grant = grantUntil(13, 0, false)
	c := newCheckTest(t, &granted, unusableSocket)
	c.want(t, "kid", true, "")
}

func TestLoginCheckFallbackAllowsWithoutAStateFile(t *testing.T) {
	c := newCheckTest(t, nil, unusableSocket, "state file missing or empty, allowing the login")
	c.want(t, "kid", true, "")
}

func TestLoginCheckFallbackAllowsACorruptStateFile(t *testing.T) {
	c := newCheckTest(t, nil, unusableSocket, "state file unusable, allowing the login")
	if err := os.WriteFile(c.check.StateFile, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.want(t, "kid", true, "")
}

// serveOnce plays a client that reads the request, then lets reply act on the connection.
func serveOnce(t *testing.T, socket string, reply func(conn net.Conn)) {
	t.Helper()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := bufio.NewReader(conn).ReadString('\n'); err == nil {
			reply(conn)
		}
	}()
}

func TestLoginCheckFallsBackWhenTheClientCantDecide(t *testing.T) {
	denying := statusState(map[string]int64{day: usedUpSeconds})
	for name, answer := range map[string]string{
		"error answer":     "error malformed request\n",
		"nonsense":         "maybe\n",
		"cut off":          "allow",
		"nothing at all":   "",
		"no reason denied": "deny\n",
	} {
		t.Run(name, func(t *testing.T) {
			c := newCheckTest(t, &denying, unusableSocket)
			serveOnce(t, c.check.Socket, func(conn net.Conn) { io.WriteString(conn, answer) })
			c.want(t, "kid", false, "budget_used_up")
		})
	}
}

func TestLoginCheckFallsBackWhenTheClientStaysSilent(t *testing.T) {
	denying := statusState(map[string]int64{day: usedUpSeconds})
	c := newCheckTest(t, &denying, unusableSocket)
	serveOnce(t, c.check.Socket, func(net.Conn) { time.Sleep(5 * askTimeout) })

	started := time.Now()
	c.want(t, "kid", false, "budget_used_up")
	if took := time.Since(started); took > 3*askTimeout {
		t.Errorf("check took %v, want about %v", took, askTimeout)
	}
}

func TestLoginCheckAllowsWithoutAUserName(t *testing.T) {
	denying := statusState(map[string]int64{day: usedUpSeconds})
	c := newCheckTest(t, &denying, "login check without a user name (no argument and no PAM_USER), allowing")
	c.want(t, "", true, "")
}

func TestLoginCheckFallbackAllowsWhenTheStateFileIsNotReadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read anything")
	}
	denying := statusState(map[string]int64{day: usedUpSeconds})
	c := newCheckTest(t, &denying, unusableSocket)
	if err := os.Chmod(c.check.StateFile, 0); err != nil {
		t.Fatal(err)
	}
	c.want(t, "kid", true, "")
}

func TestLoginCheckDoesNotAskForANameThatBreaksTheProtocol(t *testing.T) {
	c := newCheckTest(t, nil, unusableSocket, "state file missing or empty, allowing the login")
	c.check.Socket = startCheckServer(t, newState(), time.Second)
	// The server would answer an error for "kid\ncheck", but nothing may be sent at all.
	c.want(t, "kid\ncheck x", true, "")
}

func TestVerdictMessage(t *testing.T) {
	for reason, want := range map[string]string{
		"budget_used_up":         "Screen time is used up for today.",
		"denied_window":          "Screen time is not allowed at this time of day.",
		"outside_allowed_window": "Screen time is not allowed at this time of day.",
		"something_new":          "Screen time does not allow this login: something_new",
	} {
		if got := (Verdict{Reason: reason}).Message(); got != want {
			t.Errorf("message for %s: %q, want %q", reason, got, want)
		}
	}
}
