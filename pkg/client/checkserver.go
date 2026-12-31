package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// The socket speaks a one-line protocol, see design/client.md and design/applet.md. The login
// check is "check <username>\n", answered "allow\n", "deny <reason>\n" or "error <what>\n"; the
// last one means the client could not decide, and the asker then decides from the state file
// itself. The applet's "status [<username>]\n" is answered with one JSON line, and
// "request <span> <note>\n" with "ok\n" or "error <what>\n".
const (
	defaultCheckTimeout = 2 * time.Second
	// defaultHandlerDeadline gives a request more than its read timeout, for the decision.
	defaultHandlerDeadline = 4 * time.Second
	// maxRequestBytes bounds a request, newline included: the longest is a request with a note
	// of maxNoteRunes characters of 4 bytes each. User names are far shorter.
	maxRequestBytes = len("request 180 \n") + 4*maxNoteRunes
	// maxAnswerBytes bounds what a client reads back, the status JSON being the longest answer.
	maxAnswerBytes = 16 << 10

	// minRequestInterval is the least time between two requests of one user.
	minRequestInterval = time.Minute

	// maxConnections bounds the requests served at once, so a flood can't pile up goroutines.
	maxConnections = 32
	// An accept that fails is retried after minAcceptPause, doubling up to maxAcceptPause.
	minAcceptPause = 5 * time.Millisecond
	maxAcceptPause = time.Second
	// dropLogInterval limits the log line for refused connections to one per interval.
	dropLogInterval = time.Second

	// Anybody may connect: the server asks the kernel who the caller is, and answers a user only
	// about their own account. Root may ask about any. See design/security.md.
	checkDirMode    = 0o755
	checkSocketMode = 0o666
)

// UIDLookup finds a local user by name; found is false for an unknown one.
type UIDLookup func(username string) (uid uint32, found bool, err error)

// SystemUIDLookup is the real user database.
func SystemUIDLookup(username string) (uint32, bool, error) {
	account, err := user.Lookup(username)
	var unknown user.UnknownUserError
	if errors.As(err, &unknown) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return 0, false, fmt.Errorf("uid of %s: %w", username, err)
	}
	return uint32(uid), true, nil
}

// Verdict is the answer to a login check.
type Verdict struct {
	Allowed bool
	// Reason says why a login is denied; it is one line.
	Reason string
	// WouldDeny is the reason the login would have been denied in armed mode; set only for a
	// login that test mode allowed.
	WouldDeny string
	// UID is the account the verdict is about, if it is a local one.
	UID uint32
}

// statusSource is what the check asks: the counter, or a stored State.
type statusSource interface {
	Status(uid uint32, now time.Time) (UserStatus, error)
	// Enforcing is false in test mode, where nobody is refused.
	Enforcing() bool
}

// userSource is what the socket serves: the counter. Only it takes requests, as a stored State
// is read-only.
type userSource interface {
	statusSource
	Report(uid uint32, now time.Time) (StatusReport, error)
	SetRequest(uid uint32, request Request)
	// RecordEvent queues a refused or, in test mode, simulated login for the server's log.
	RecordEvent(uid uint32, kind EventKind, simulated bool, text string)
}

// decideLogin denies only a managed user who is not allowed now, and only when enforcing: in test
// mode it allows and says what it would have denied. What can't be worked out (an unknown name,
// an unreadable status) is allowed and logged: a broken check must not lock out the parents too.
func decideLogin(status statusSource, lookup UIDLookup, username string, now time.Time) Verdict {
	uid, found, err := lookup(username)
	if err != nil {
		log.Error().Err(err).Str("user", username).Msg("login check: user lookup failed, allowing")
		return Verdict{Allowed: true}
	}
	if !found {
		return Verdict{Allowed: true}
	}
	userStatus, err := status.Status(uid, now)
	if err != nil {
		log.Error().Err(err).Str("user", username).Msg("login check: status unknown, allowing")
		return Verdict{Allowed: true}
	}
	if !userStatus.Managed || userStatus.Allowed {
		return Verdict{Allowed: true}
	}
	if !status.Enforcing() {
		log.Info().Str("user", username).Str("reason", string(userStatus.Reason)).Msg("login check: test mode, would deny")
		return Verdict{Allowed: true, WouldDeny: string(userStatus.Reason), UID: uid}
	}
	return Verdict{Reason: string(userStatus.Reason), UID: uid}
}

// validUsername keeps a name to one token, so it can't smuggle a second line into a request.
func validUsername(name string) bool {
	return name != "" && len(name) <= maxRequestBytes-len("check \n") &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// socketPeerUID is the uid the kernel recorded when the caller connected (SO_PEERCRED), which
// the caller can't fake.
func socketPeerUID(conn net.Conn) (uint32, error) {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if credErr != nil {
		return 0, credErr
	}
	return cred.Uid, nil
}

// CheckServer answers login checks on a socket from the running counter.
type CheckServer struct {
	source userSource
	lookup UIDLookup
	now    func() time.Time
	newID  func() string
	// lastRequest is when each uid last queued a request, to keep a child from flooding the parent.
	mu          sync.Mutex
	lastRequest map[uint32]time.Time
	// lastDenied is when each uid's refusal was last recorded as an event.
	lastDenied map[uint32]time.Time
	// peerUID tells who is on the other end of a connection; tests replace it.
	peerUID func(conn net.Conn) (uint32, error)
	// timeout bounds reading the request, and then writing the answer.
	timeout time.Duration
	// handlerDeadline bounds a whole request, answer included.
	handlerDeadline time.Duration
}

func NewCheckServer(source userSource, lookup UIDLookup, now func() time.Time) *CheckServer {
	return &CheckServer{source: source, lookup: lookup, now: now, newID: newRequestID, lastRequest: map[uint32]time.Time{}, lastDenied: map[uint32]time.Time{}, peerUID: socketPeerUID, timeout: defaultCheckTimeout, handlerDeadline: defaultHandlerDeadline}
}

// ListenCheckSocket makes the socket's directory 0755 and the socket 0666, owned by the client.
// A stale socket file from an earlier run is replaced; anything else at the path is refused.
func ListenCheckSocket(path string) (net.Listener, error) {
	if err := ownedDir(filepath.Dir(path), checkDirMode); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("check socket: %w", err)
	case info.Mode().Type() != fs.ModeSocket:
		return nil, fmt.Errorf("check socket: %s exists and is not a socket", path)
	default:
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("check socket: remove stale socket: %w", err)
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("check socket: %w", err)
	}
	if err := os.Chmod(path, checkSocketMode); err != nil {
		listener.Close()
		return nil, fmt.Errorf("check socket: %w", err)
	}
	return listener, nil
}

// Serve answers one request per connection until ctx ends, then closes the listener (which
// removes the socket file) and waits for the requests in flight. It survives what a local user
// can do to it: an accept that fails is retried with a growing pause, as net/http does, and no
// more than maxConnections requests are served at once, the rest are closed unanswered (the
// asker then decides for itself).
func (s *CheckServer) Serve(ctx context.Context, listener net.Listener) {
	var connections sync.WaitGroup
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	slots := make(chan struct{}, maxConnections)
	var pause time.Duration
	var lastDropLogged time.Time
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				connections.Wait()
				return
			}
			pause = min(max(2*pause, minAcceptPause), maxAcceptPause)
			log.Error().Err(err).Dur("retry_in", pause).Msg("login check: accept failed, retrying")
			select {
			case <-time.After(pause):
			case <-ctx.Done():
			}
			continue
		}
		pause = 0
		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			if time.Since(lastDropLogged) > dropLogInterval {
				lastDropLogged = time.Now()
				log.Debug().Int("max", maxConnections).Msg("login check: too many connections, closing one")
			}
			continue
		}
		connections.Go(func() {
			defer func() { <-slots }()
			s.serveConn(conn)
		})
	}
}

func (s *CheckServer) serveConn(conn net.Conn) {
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(s.timeout)); err != nil {
		log.Error().Err(err).Msg("login check: set deadline")
		return
	}
	// The decision runs on its own goroutine: a user lookup can hang (an unreachable directory
	// service), and must neither keep the slot nor delay shutdown. The goroutine is left behind.
	answers := make(chan string, 1)
	go func() { answers <- s.respond(conn) }()
	var answer string
	select {
	case answer = <-answers:
	case <-time.After(s.handlerDeadline):
		log.Error().Dur("deadline", s.handlerDeadline).Msg("login check: request took too long")
		answer = "error timeout"
	}
	// A request that timed out has used up the read deadline, but still gets its answer.
	if err := conn.SetWriteDeadline(time.Now().Add(s.timeout)); err != nil {
		log.Error().Err(err).Msg("login check: set deadline")
		return
	}
	if _, err := io.WriteString(conn, answer+"\n"); err != nil {
		log.Debug().Err(err).Msg("login check: answer not delivered")
	}
}

// respond reads the request and works out the answer line.
func (s *CheckServer) respond(conn net.Conn) string {
	peer, err := s.peerUID(conn)
	if err != nil {
		log.Error().Err(err).Msg("login check: caller unknown")
		return "error caller unknown"
	}
	return s.answer(conn, peer)
}

func (s *CheckServer) answer(conn net.Conn, peer uint32) string {
	line, err := bufio.NewReader(io.LimitReader(conn, int64(maxRequestBytes))).ReadString('\n')
	if err != nil {
		var netErr net.Error
		switch {
		case errors.As(err, &netErr) && netErr.Timeout():
			return "error request timed out"
		case err == io.EOF && len(line) == maxRequestBytes:
			return "error request too long"
		default:
			return "error incomplete request"
		}
	}
	command, argument, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
	switch command {
	case "check":
		return s.check(peer, argument)
	case "status":
		return s.status(peer, argument)
	case "request":
		return s.request(peer, argument)
	default:
		return "error malformed request"
	}
}

// ownAccount tells whether peer may ask about username: root about anybody, others only about
// themselves.
func (s *CheckServer) ownAccount(peer uint32, username string) bool {
	if peer == 0 {
		return true
	}
	uid, found, err := s.lookup(username)
	if err != nil || !found || uid != peer {
		log.Warn().Err(err).Uint32("peer_uid", peer).Str("user", username).Msg("socket: asked about another account")
		return false
	}
	return true
}

func (s *CheckServer) check(peer uint32, username string) string {
	if !validUsername(username) {
		return "error malformed request"
	}
	if !s.ownAccount(peer, username) {
		return "error not allowed"
	}
	verdict := decideLogin(s.source, s.lookup, username, s.now())
	s.recordDenial(verdict)
	if verdict.Allowed {
		return "allow"
	}
	return "deny " + verdict.Reason
}

// recordDenial queues a refused login, or one that test mode let through, as an event, at most
// once per deniedEventInterval for a user: a lock screen asks on every password try.
func (s *CheckServer) recordDenial(verdict Verdict) {
	reason := verdict.Reason
	if verdict.WouldDeny != "" {
		reason = verdict.WouldDeny
	}
	if reason == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if last, ok := s.lastDenied[verdict.UID]; ok && now.Sub(last) < deniedEventInterval {
		return
	}
	s.lastDenied[verdict.UID] = now
	s.source.RecordEvent(verdict.UID, EventLoginDenied, verdict.WouldDeny != "", reasonText(rules.Reason(reason)))
}

// status answers with the JSON line about the caller, or about username if given.
func (s *CheckServer) status(peer uint32, username string) string {
	uid := peer
	if username != "" {
		if !validUsername(username) {
			return "error malformed request"
		}
		if !s.ownAccount(peer, username) {
			return "error not allowed"
		}
		var found bool
		var err error
		if uid, found, err = s.lookup(username); err != nil || !found {
			return "error unknown user"
		}
	}
	report, err := s.source.Report(uid, s.now())
	if err != nil {
		log.Error().Err(err).Uint32("uid", uid).Msg("socket: status unknown")
		return "error status unknown"
	}
	line, err := json.Marshal(report)
	if err != nil {
		log.Error().Err(err).Msg("socket: encode status")
		return "error status unknown"
	}
	return string(line)
}

// request queues the caller's request for more time, replacing the one before.
func (s *CheckServer) request(peer uint32, arguments string) string {
	spanMinutes, note, err := parseRequestArguments(arguments)
	if err != nil {
		return "error " + err.Error()
	}
	status, err := s.source.Status(peer, s.now())
	if err != nil {
		log.Error().Err(err).Uint32("uid", peer).Msg("socket: status unknown, request refused")
		return "error status unknown"
	}
	if !status.Managed {
		return "error not managed"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.Sub(s.lastRequest[peer]) < minRequestInterval {
		return "error too soon"
	}
	s.lastRequest[peer] = now
	s.source.SetRequest(peer, Request{ID: s.newID(), SpanMinutes: spanMinutes, Note: note, Made: now, State: RequestPending})
	log.Info().Uint32("uid", peer).Int("span_minutes", spanMinutes).Msg("socket: time request queued")
	return "ok"
}
