package server

import (
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"sync"
	"time"
)

const (
	sessionIdleLimit = 30 * 24 * time.Hour

	loginFailureWindow = 15 * time.Minute
	maxFailuresPerIP   = 5
	maxParallelBcrypt  = 2
	// maxTrackedClients is when the limiter starts dropping clients whose attempts have expired.
	maxTrackedClients = 1000
)

// session is tied to the password hash it was made with: changing the password, which the
// set-password command does from another process, ends all sessions.
type session struct {
	csrf         string
	passwordHash string
	lastUsed     time.Time
	// flash is what the last action did, for the next page this session loads to show once.
	flash string
}

// sessions keeps the logged-in browsers in memory; a restart logs everybody out.
type sessions struct {
	mu   sync.Mutex
	byID map[string]*session
}

func newSessions() *sessions { return &sessions{byID: map[string]*session{}} }

func randomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// start makes a session and returns its ID, which goes into the cookie.
func (s *sessions) start(now time.Time, passwordHash string) (string, error) {
	id, err := randomToken()
	if err != nil {
		return "", err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for oldID, old := range s.byID {
		if now.Sub(old.lastUsed) > sessionIdleLimit {
			delete(s.byID, oldID)
		}
	}
	s.byID[id] = &session{csrf: csrf, passwordHash: passwordHash, lastUsed: now}
	return id, nil
}

// use returns the session's CSRF token and counts the visit as use, or false if there is no such
// session, it has been idle too long, or the password has changed since it was made.
func (s *sessions) use(id, passwordHash string, now time.Time) (csrf string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.byID[id]
	if !ok {
		return "", false
	}
	if now.Sub(found.lastUsed) > sessionIdleLimit || found.passwordHash != passwordHash {
		delete(s.byID, id)
		return "", false
	}
	found.lastUsed = now
	return found.csrf, true
}

// setFlash keeps a message for the session's next page. It lives with the session, not in a
// cookie, so the message cannot be made up by the browser.
func (s *sessions) setFlash(id, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found, ok := s.byID[id]; ok {
		found.flash = message
	}
}

// takeFlash returns the session's message, if any, and forgets it.
func (s *sessions) takeFlash(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.byID[id]
	if !ok {
		return ""
	}
	message := found.flash
	found.flash = ""
	return message
}

func (s *sessions) end(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
}

// loginLimiter refuses further logins from a client after too many failures in a window. It
// lives in memory. There is deliberately no limit over all clients together: a child on the home
// network could use it to lock the parent out.
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{attempts: map[string][]time.Time{}} }

// clientKey names the client an address belongs to: the address, with IPv6 addresses grouped
// by their /64, since one machine usually has a whole /64 to choose from.
func clientKey(addr netip.Addr) string {
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// reserve counts an attempt by the client and says whether it may go on. Use forgive when the
// attempt turns out right.
func (l *loginLimiter) reserve(client string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.attempts) > maxTrackedClients {
		for other, times := range l.attempts {
			if now.Sub(times[len(times)-1]) >= loginFailureWindow {
				delete(l.attempts, other)
			}
		}
	}
	recent := l.attempts[client]
	for len(recent) > 0 && now.Sub(recent[0]) >= loginFailureWindow {
		recent = recent[1:]
	}
	if len(recent) >= maxFailuresPerIP {
		l.attempts[client] = recent
		return false
	}
	l.attempts[client] = append(recent, now)
	return true
}

// forgive forgets the client's earlier attempts: it knows the password.
func (l *loginLimiter) forgive(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, client)
}
