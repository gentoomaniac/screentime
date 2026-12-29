package client

import (
	"bufio"
	"context"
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
)

// The login check is a one-line protocol on a Unix socket, see design/client.md: the request is
// "check <username>\n", the answer "allow\n", "deny <reason>\n" or "error <what>\n". The last
// one means the client could not decide; the asker then decides from the state file itself.
const (
	defaultCheckTimeout = 2 * time.Second
	// defaultHandlerDeadline gives a request more than its read timeout, for the decision.
	defaultHandlerDeadline = 4 * time.Second
	// maxRequestBytes bounds a request, newline included; user names are far shorter.
	maxRequestBytes = 256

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
}

// statusSource is what the check asks: the counter, or a stored State.
type statusSource interface {
	Status(uid uint32, now time.Time) (UserStatus, error)
}

// decideLogin denies only a managed user who is not allowed now. What can't be worked out (an
// unknown name, an unreadable status) is allowed and logged: a broken check must not lock out
// the parents too.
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
	return Verdict{Reason: string(userStatus.Reason)}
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
	status statusSource
	lookup UIDLookup
	now    func() time.Time
	// peerUID tells who is on the other end of a connection; tests replace it.
	peerUID func(conn net.Conn) (uint32, error)
	// timeout bounds reading the request, and then writing the answer.
	timeout time.Duration
	// handlerDeadline bounds a whole request, answer included.
	handlerDeadline time.Duration
}

func NewCheckServer(status statusSource, lookup UIDLookup, now func() time.Time) *CheckServer {
	return &CheckServer{status: status, lookup: lookup, now: now, peerUID: socketPeerUID, timeout: defaultCheckTimeout, handlerDeadline: defaultHandlerDeadline}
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
	line, err := bufio.NewReader(io.LimitReader(conn, maxRequestBytes)).ReadString('\n')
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
	username, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "check ")
	if !ok || !validUsername(username) {
		return "error malformed request"
	}
	if peer != 0 {
		uid, found, err := s.lookup(username)
		if err != nil || !found || uid != peer {
			log.Warn().Err(err).Uint32("peer_uid", peer).Str("user", username).Msg("login check: asked about another account")
			return "error not allowed"
		}
	}
	verdict := decideLogin(s.status, s.lookup, username, s.now())
	if verdict.Allowed {
		return "allow"
	}
	return "deny " + verdict.Reason
}
