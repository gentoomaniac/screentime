package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// usedUpSeconds is the used seconds of statusState that leave no minute of the 100 left.
const usedUpSeconds = 600 + 100*60

var testUsers = map[string]uint32{"kid": 1000, "parent": 1001}

func lookupTestUser(name string) (uint32, bool, error) {
	uid, found := testUsers[name]
	return uid, found, nil
}

// shortTempDir is a temp dir whose path fits a socket path (108 bytes).
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(os.Getenv("TMPDIR"), "ck")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// startCheckServer serves state to a caller that is root, see startCheckServerFor.
func startCheckServer(t *testing.T, state State, timeout time.Duration) string {
	t.Helper()
	return startCheckServerFor(t, state, timeout, func(net.Conn) (uint32, error) { return 0, nil })
}

// stateSource serves a State and keeps the requests it is told to store, by uid.
type stateSource struct {
	State
	requests map[uint32]Request
	// events are the events the server recorded.
	events []Event
	// now is the clock of a server started with startRequestServer; tests move it.
	now time.Time
}

func (s *stateSource) RecordEvent(uid uint32, kind EventKind, simulated bool, text string) {
	s.events = append(s.events, Event{Time: s.now, UID: uid, Kind: kind, Simulated: simulated, Text: text})
}

func (s *stateSource) SetRequest(uid uint32, request Request) {
	if s.requests == nil {
		s.requests = map[uint32]Request{}
	}
	s.requests[uid] = request
}

// startCheckServerFor serves state on a socket in a fresh directory at noon to callers whose uid
// peerUID names, and returns the socket's path.
func startCheckServerFor(t *testing.T, state State, timeout time.Duration, peerUID func(net.Conn) (uint32, error)) string {
	t.Helper()
	path, _ := startRequestServer(t, state, timeout, peerUID)
	return path
}

// startRequestServer is startCheckServerFor that also returns the source, to see the requests it
// was given. Request ids are "request-1", "request-2" and so on.
func startRequestServer(t *testing.T, state State, timeout time.Duration, peerUID func(net.Conn) (uint32, error)) (string, *stateSource) {
	t.Helper()
	path := filepath.Join(shortTempDir(t), "run", "check.sock")
	listener, err := ListenCheckSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	source := &stateSource{State: state, now: noon}
	ids := 0
	serveOn(t, listener, source, timeout, peerUID, func(s *CheckServer) {
		s.now = func() time.Time { return source.now }
		s.newID = func() string {
			ids++
			return fmt.Sprintf("request-%d", ids)
		}
	})
	return path, source
}

// serveOn serves source on listener until the test ends.
func serveOn(t *testing.T, listener net.Listener, source userSource, timeout time.Duration, peerUID func(net.Conn) (uint32, error), options ...func(*CheckServer)) {
	t.Helper()
	server := NewCheckServer(source, lookupTestUser, func() time.Time { return noon })
	server.timeout = timeout
	server.peerUID = peerUID
	for _, option := range options {
		option(server)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		server.Serve(ctx, listener)
		close(done)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
}

func asRoot(net.Conn) (uint32, error) { return 0, nil }

// failingAcceptOnce is a listener whose first accept fails the way a full file table does.
type failingAcceptOnce struct {
	net.Listener
	failed atomic.Bool
}

func (l *failingAcceptOnce) Accept() (net.Conn, error) {
	if !l.failed.Swap(true) {
		return nil, errors.New("too many open files")
	}
	return l.Listener.Accept()
}

// exchange sends raw bytes, ends the request, and returns the answer up to the end of its line.
func exchange(t *testing.T, path, request string) string {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	conn.(*net.UnixConn).CloseWrite() // a request that ends without a newline is cut off
	answer, err := bufioLine(conn)
	if err != nil {
		t.Fatalf("answer to %.20q: %v", request, err)
	}
	return answer
}

func bufioLine(conn net.Conn) (string, error) {
	var line []byte
	one := make([]byte, 1)
	for {
		if _, err := conn.Read(one); err != nil {
			return string(line), err
		}
		if one[0] == '\n' {
			return string(line), nil
		}
		line = append(line, one[0])
	}
}

func TestCheckServerAnswers(t *testing.T) {
	captureLogs(t)
	path := startCheckServer(t, statusState(map[string]int64{day: usedUpSeconds}), time.Second)

	for name, tc := range map[string]struct{ request, want string }{
		"managed and out of time": {"check kid\n", "deny budget_used_up"},
		"unmanaged user":          {"check parent\n", "allow"},
		"unknown user":            {"check ghost\n", "allow"},
		"no user":                 {"check \n", "error malformed request"},
		"two names":               {"check kid parent\n", "error malformed request"},
		"other command":           {"open kid\n", "error malformed request"},
		"no command":              {"\n", "error malformed request"},
		"cut off":                 {"check kid", "error incomplete request"},
		"oversized":               {"check " + strings.Repeat("a", maxRequestBytes) + "\n", "error request too long"},
		"largest valid name":      {"check " + strings.Repeat("a", maxRequestBytes-len("check \n")) + "\n", "allow"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := exchange(t, path, tc.request); got != tc.want {
				t.Errorf("answer %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCheckServerAnswersACallerOnlyAboutTheirOwnAccount(t *testing.T) {
	state := statusState(map[string]int64{day: usedUpSeconds})
	const refused = "socket: asked about another account"
	for name, tc := range map[string]struct {
		peer            uint32
		request, answer string
		logs            []string
	}{
		"themselves, out of time": {1000, "check kid\n", "deny budget_used_up", nil},
		"themselves, unmanaged":   {1001, "check parent\n", "allow", nil},
		"another account":         {1000, "check parent\n", "error not allowed", []string{refused}},
		"an unknown account":      {1000, "check ghost\n", "error not allowed", []string{refused}},
		"root, anybody":           {0, "check kid\n", "deny budget_used_up", nil},
		"root, an unknown name":   {0, "check ghost\n", "allow", nil},
	} {
		t.Run(name, func(t *testing.T) {
			captureLogs(t, tc.logs...)
			path := startCheckServerFor(t, state, time.Second, func(net.Conn) (uint32, error) { return tc.peer, nil })
			if got := exchange(t, path, tc.request); got != tc.answer {
				t.Errorf("answer %q, want %q", got, tc.answer)
			}
		})
	}
}

func TestCheckServerReadsTheCallersUIDFromTheKernel(t *testing.T) {
	captureLogs(t, "socket: asked about another account")
	if os.Getuid() == 0 {
		t.Skip("root may ask about anybody")
	}
	own := uint32(os.Getuid())
	users := map[string]uint32{"me": own, "other": own + 1}
	lookup := func(name string) (uint32, bool, error) { uid, ok := users[name]; return uid, ok, nil }
	state := newState()
	state.Mode = ModeArmed
	state.Users[own] = statusState(map[string]int64{day: usedUpSeconds}).Users[1000]

	path := filepath.Join(shortTempDir(t), "check.sock")
	listener, err := ListenCheckSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		NewCheckServer(&stateSource{State: state}, lookup, func() time.Time { return noon }).Serve(ctx, listener)
		close(done)
	}()
	defer func() {
		stop()
		<-done
	}()

	if got := exchange(t, path, "check me\n"); got != "deny budget_used_up" {
		t.Errorf("asking about myself: %q", got)
	}
	if got := exchange(t, path, "check other\n"); got != "error not allowed" {
		t.Errorf("asking about another: %q", got)
	}
}

func TestCheckServerKeepsServingAfterAFailedAccept(t *testing.T) {
	captureLogs(t, "login check: accept failed, retrying")
	path := filepath.Join(shortTempDir(t), "check.sock")
	listener, err := ListenCheckSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, &failingAcceptOnce{Listener: listener}, &stateSource{State: statusState(map[string]int64{day: usedUpSeconds})}, time.Second, asRoot)

	if got := exchange(t, path, "check kid\n"); got != "deny budget_used_up" {
		t.Errorf("answer %q, want a deny after the failed accept", got)
	}
}

func TestCheckServerClosesConnectionsOverTheLimitAtOnce(t *testing.T) {
	captureLogs(t)
	path := startCheckServer(t, statusState(map[string]int64{day: usedUpSeconds}), 10*time.Second)

	var held []net.Conn
	for range 32 {
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	extra, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	if err := extra.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := extra.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("read on the connection over the limit: %v, want it closed (EOF)", err)
	}

	for _, conn := range held {
		conn.Close()
	}
	// The slots come free as the server notices the closed connections.
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(conn, "check kid\n")
		conn.(*net.UnixConn).CloseWrite()
		answer, err := bufioLine(conn)
		conn.Close()
		if err == nil {
			if answer != "deny budget_used_up" {
				t.Fatalf("answer %q after the flood, want a deny", answer)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no answer after the flood: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCheckServerFreesTheSlotOfARequestThatHangs(t *testing.T) {
	// More hanging requests than slots: each must give its slot back for the next to be answered.
	const hangs = 33
	logs := make([]string, hangs)
	for i := range logs {
		logs[i] = "login check: request took too long"
	}
	captureLogs(t, logs...)
	path := filepath.Join(shortTempDir(t), "check.sock")
	listener, err := ListenCheckSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	stuck := make(chan struct{})
	serveOn(t, listener, &stateSource{State: statusState(map[string]int64{day: usedUpSeconds})}, time.Second, asRoot, func(s *CheckServer) {
		s.handlerDeadline = 20 * time.Millisecond
		s.lookup = func(name string) (uint32, bool, error) {
			if name == "hang" {
				<-stuck
			}
			return lookupTestUser(name)
		}
	})
	// Registered after serveOn's cleanup, so it runs first: the stuck lookups end before the
	// server's shutdown (and the log check) look at them.
	t.Cleanup(func() { close(stuck) })

	for i := range hangs {
		if got := exchange(t, path, "check hang\n"); got != "error timeout" {
			t.Fatalf("hanging request %d: answer %q, want a timeout error", i, got)
		}
	}
	if got := exchange(t, path, "check kid\n"); got != "deny budget_used_up" {
		t.Errorf("answer %q after the hangs, want a deny", got)
	}
}

func TestCheckServerAllowsAManagedUserWithTimeLeft(t *testing.T) {
	captureLogs(t)
	path := startCheckServer(t, statusState(map[string]int64{day: 630}), time.Second)
	if got := exchange(t, path, "check kid\n"); got != "allow" {
		t.Errorf("answer %q, want allow", got)
	}
}

func TestCheckServerHonoursAGrantThatDoesNotCount(t *testing.T) {
	captureLogs(t)
	state := statusState(map[string]int64{day: usedUpSeconds})
	state.Users[1000].Answer.Grant = grantUntil(13, 0, false)
	path := startCheckServer(t, state, time.Second)
	if got := exchange(t, path, "check kid\n"); got != "allow" {
		t.Errorf("answer %q, want allow", got)
	}
}

func TestCheckServerTimesOutOnASilentAsker(t *testing.T) {
	captureLogs(t)
	path := startCheckServer(t, newState(), 50*time.Millisecond)
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := bufioLine(conn)
	if err != nil {
		t.Fatal(err)
	}
	if got != "error request timed out" {
		t.Errorf("answer %q, want a timeout error", got)
	}
}

func TestListenCheckSocketPermissions(t *testing.T) {
	captureLogs(t)
	parent := shortTempDir(t)
	dir := filepath.Join(parent, "run")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := ListenCheckSocket(filepath.Join(dir, "check.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	for path, want := range map[string]os.FileMode{dir: 0o755, filepath.Join(dir, "check.sock"): 0o666} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode %v, want %v", path, info.Mode().Perm(), want)
		}
	}
}

func TestListenCheckSocketReplacesAStaleSocket(t *testing.T) {
	captureLogs(t)
	path := filepath.Join(shortTempDir(t), "check.sock")
	stale, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close() // leaves the file, like a crashed run

	listener, err := ListenCheckSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
}

func TestListenCheckSocketRefusesAFileThatIsNotASocket(t *testing.T) {
	captureLogs(t)
	path := filepath.Join(shortTempDir(t), "check.sock")
	if err := os.WriteFile(path, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}

	if listener, err := ListenCheckSocket(path); err == nil {
		listener.Close()
		t.Fatal("listening over a regular file worked, want an error")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff("precious", string(content)); diff != "" {
		t.Errorf("file changed (-want +got):\n%s", diff)
	}
}

func TestCheckServerRemovesTheSocketWhenStopped(t *testing.T) {
	captureLogs(t)
	path := filepath.Join(shortTempDir(t), "check.sock")
	listener, err := ListenCheckSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	NewCheckServer(&stateSource{State: newState()}, lookupTestUser, func() time.Time { return noon }).Serve(ctx, listener)

	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("socket after stop: %v, want it removed", err)
	}
}
