package server

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

const testPassword = "correct horse"

// webEnv is the web page on an in-memory database with a clock the test sets. Every test starts
// on Tuesday 2026-12-29 12:00 UTC with child Anna (120 minutes a day), a password set and nobody
// logged in.
type webEnv struct {
	t     testing.TB
	store *store.Store
	web   *Web
	// pusher sends to whatever endpoints the test stores as devices; wait for it with
	// pusher.queued.Wait().
	pusher *Pusher
	mux    *http.ServeMux
	now    time.Time

	cookie string // "name=value" of the logged-in session, empty before login
	csrf   string
	anna   store.Child

	// Anything the page logs as an error, or a 5xx answer, fails the test unless it expects it.
	logs              bytes.Buffer
	expectServerError bool
}

func newWebEnv(t testing.TB) *webEnv {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	e := &webEnv{t: t, store: db, now: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)}
	previousLogger := log.Logger
	log.Logger = zerolog.New(&e.logs)
	t.Cleanup(func() {
		log.Logger = previousLogger
		if !e.expectServerError && e.logs.Len() > 0 {
			t.Errorf("the web page logged: %s", e.logs.String())
		}
	})
	e.pusher = newTestPusher(t, db)
	e.web = NewWeb(db, time.UTC, func() time.Time { return e.now }, "AB:CD", e.pusher, nil)
	e.mux = http.NewServeMux()
	e.web.Register(e.mux)

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	e.inTx(func(tx *store.Tx) error {
		var err error
		e.anna, err = tx.AddChild("Anna")
		if err != nil {
			return err
		}
		return tx.SetPasswordHash(string(hash))
	})
	return e
}

// newTestPusher is a running pusher that stops with the test.
func newTestPusher(t testing.TB, db *store.Store) *Pusher {
	t.Helper()
	keys, err := LoadVAPIDKeys(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pusher := NewPusher(db, keys, "https://example.test/contact")
	// The tests' push service is on loopback, which the real dialer refuses.
	pusher.client.Transport = http.DefaultTransport
	ctx, stop := context.WithCancel(context.Background())
	go pusher.Run(ctx)
	t.Cleanup(stop)
	return pusher
}

func (e *webEnv) inTx(fn func(*store.Tx) error) {
	e.t.Helper()
	if err := e.store.InTx(context.Background(), fn); err != nil {
		e.t.Fatal(err)
	}
}

// request is one HTTP request to the web page.
type request struct {
	method string
	path   string
	form   url.Values
	header map[string]string
	ip     string
}

func (e *webEnv) serve(req request) *httptest.ResponseRecorder {
	e.t.Helper()
	var body *strings.Reader
	if req.form != nil {
		body = strings.NewReader(req.form.Encode())
	} else {
		body = strings.NewReader("")
	}
	r := httptest.NewRequest(req.method, req.path, body)
	if req.form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if e.cookie != "" {
		r.Header.Set("Cookie", e.cookie)
	}
	for name, value := range req.header {
		r.Header.Set(name, value)
	}
	r.RemoteAddr = "192.0.2.1:5555"
	if req.ip != "" {
		r.RemoteAddr = net.JoinHostPort(req.ip, "5555")
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, r)
	if rec.Code >= 500 && !e.expectServerError {
		e.t.Errorf("%s %s answered %d: %s", req.method, req.path, rec.Code, rec.Body)
	}
	return rec
}

func (e *webEnv) get(path string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.serve(request{method: http.MethodGet, path: path})
}

// post sends a form with the session's CSRF token added.
func (e *webEnv) post(path string, form url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	form.Set("csrf", e.csrf)
	return e.serve(request{method: http.MethodPost, path: path, form: form})
}

func (e *webEnv) tryLogin(password, ip string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.serve(request{method: http.MethodPost, path: "/login", form: url.Values{"password": {password}}, ip: ip})
}

// logIn logs in with the right password and remembers the session cookie and CSRF token.
func (e *webEnv) logIn() {
	e.t.Helper()
	rec := e.tryLogin(testPassword, "")
	if rec.Code != http.StatusSeeOther {
		e.t.Fatalf("login status = %d, want a redirect; body: %s", rec.Code, rec.Body)
	}
	cookie := rec.Result().Cookies()[0]
	e.cookie = cookie.Name + "=" + cookie.Value

	// The CSRF token is in every form of a page; the logout button is on all of them.
	page := e.get("/").Body.String()
	_, after, found := strings.Cut(page, `name="csrf" value="`)
	if !found {
		e.t.Fatalf("no CSRF token on the overview: %s", page)
	}
	e.csrf, _, _ = strings.Cut(after, `"`)
}

// dump is everything the pages can change, for whole-row comparisons.
type dump struct {
	Children  []store.Child
	Computers []store.Computer
	Logins    []store.Login
	// Grants are the active ones, by child name.
	Grants map[string]rules.Grant
	// GrantHistory is every grant ever set, by child name.
	GrantHistory map[string][]store.GrantRecord
	// Requests are the children's current requests for more time, by child name.
	Requests map[string]store.TimeRequest
	// Overtime is the minutes used while not allowed, by child name and budget day.
	Overtime          map[string]map[string]int
	Retention         store.Retention
	PasswordHash      string
	PushSubscriptions []store.PushSubscription
}

func (e *webEnv) dump() dump {
	e.t.Helper()
	var d dump
	e.inTx(func(tx *store.Tx) error {
		var err error
		if d.Children, err = tx.Children(); err != nil {
			return err
		}
		if d.Computers, err = tx.Computers(); err != nil {
			return err
		}
		if d.Logins, err = tx.Logins(); err != nil {
			return err
		}
		d.Grants = map[string]rules.Grant{}
		d.GrantHistory = map[string][]store.GrantRecord{}
		d.Requests = map[string]store.TimeRequest{}
		d.Overtime = map[string]map[string]int{}
		for _, child := range d.Children {
			overtime, err := tx.OvertimeMinutes(child.ID, "0000-00-00", "9999-12-31")
			if err != nil {
				return err
			}
			if len(overtime) > 0 {
				d.Overtime[child.Name] = overtime
			}
			grant, err := tx.ActiveGrant(child.ID, e.now)
			if err != nil {
				return err
			}
			if grant != (rules.Grant{}) {
				d.Grants[child.Name] = grant
			}
			history, err := tx.GrantHistory(child.ID)
			if err != nil {
				return err
			}
			if len(history) > 0 {
				d.GrantHistory[child.Name] = history
			}
			request, found, err := tx.Request(child.ID, e.now)
			if err != nil {
				return err
			}
			if found {
				d.Requests[child.Name] = request
			}
		}
		if d.Retention, err = tx.Retention(); err != nil {
			return err
		}
		if d.PushSubscriptions, err = tx.PushSubscriptions(); err != nil {
			return err
		}
		d.PasswordHash, err = tx.PasswordHash()
		return err
	})
	return d
}

// wantRedirect checks for a 303 to location.
func wantRedirect(t *testing.T, rec *httptest.ResponseRecorder, location string) {
	t.Helper()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != location {
		t.Errorf("response = %d to %q, want 303 to %q; body: %s", rec.Code, rec.Header().Get("Location"), location, rec.Body)
	}
}

func TestPagesNeedALogin(t *testing.T) {
	e := newWebEnv(t)
	before := e.dump()
	for _, req := range []request{
		{method: http.MethodGet, path: "/"},
		{method: http.MethodPost, path: "/logout", form: url.Values{}},
	} {
		wantRedirect(t, e.serve(req), "/login")
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestWithoutAPasswordTheWebPageOnlySaysHowToSetOne(t *testing.T) {
	e := newWebEnv(t)
	e.expectServerError = true // the 503 is meant
	e.inTx(func(tx *store.Tx) error { return tx.SetPasswordHash("") })
	for _, req := range []request{
		{method: http.MethodGet, path: "/"},
		{method: http.MethodGet, path: "/login"},
		{method: http.MethodPost, path: "/login", form: url.Values{"password": {""}}},
	} {
		rec := e.serve(req)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "set-password") {
			t.Errorf("%s %s = %d %q, want 503 with the set-password note", req.method, req.path, rec.Code, rec.Body)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s %s set a cookie", req.method, req.path)
		}
	}
}

func TestWrongPasswordIsRefused(t *testing.T) {
	e := newWebEnv(t)
	rec := e.tryLogin("wrong", "")
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Wrong password") {
		t.Errorf("wrong password = %d %q, want 401 saying so", rec.Code, rec.Body)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("a wrong password set cookies %v", rec.Result().Cookies())
	}
}

func TestRightPasswordSetsASafeSessionCookie(t *testing.T) {
	e := newWebEnv(t)
	rec := e.tryLogin(testPassword, "")
	wantRedirect(t, rec, "/")
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %v, want one", cookies)
	}
	got := cookies[0]
	if got.Name != sessionCookie || len(got.Value) < 40 || got.Path != "/" || !got.Secure || !got.HttpOnly ||
		got.SameSite != http.SameSiteStrictMode || got.MaxAge != 30*24*3600 {
		t.Errorf("cookie = %+v, want a long random value, path /, Secure, HttpOnly, SameSite=Strict, 30 days", got)
	}

	e.logIn()
	if rec := e.get("/"); rec.Code != http.StatusOK {
		t.Errorf("overview after login = %d, want 200", rec.Code)
	}
}

func TestLoginsAreRateLimitedPerClient(t *testing.T) {
	e := newWebEnv(t)
	for i := range maxFailuresPerIP {
		if rec := e.tryLogin("wrong", "192.0.2.7"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d = %d, want 401", i+1, rec.Code)
		}
	}
	if rec := e.tryLogin(testPassword, "192.0.2.7"); rec.Code != http.StatusTooManyRequests || len(rec.Result().Cookies()) != 0 {
		t.Errorf("the right password after too many failures = %d, want 429 and no cookie", rec.Code)
	}
	if rec := e.tryLogin(testPassword, "192.0.2.8"); rec.Code != http.StatusSeeOther {
		t.Errorf("another address = %d, want it to log in", rec.Code)
	}

	e.now = e.now.Add(loginFailureWindow)
	if rec := e.tryLogin(testPassword, "192.0.2.7"); rec.Code != http.StatusSeeOther {
		t.Errorf("after the window = %d, want it to log in", rec.Code)
	}
}

func TestOneClientCannotLockOthersOut(t *testing.T) {
	e := newWebEnv(t)
	for i := range 200 {
		e.tryLogin("wrong", fmt.Sprintf("198.51.100.%d", i%250))
	}
	if rec := e.tryLogin(testPassword, "203.0.113.1"); rec.Code != http.StatusSeeOther {
		t.Errorf("the parent's address after many failures from others = %d, want it to log in", rec.Code)
	}
}

func TestARightPasswordResetsTheClientsFailures(t *testing.T) {
	e := newWebEnv(t)
	for range maxFailuresPerIP - 1 {
		e.tryLogin("wrong", "192.0.2.7")
	}
	if rec := e.tryLogin(testPassword, "192.0.2.7"); rec.Code != http.StatusSeeOther {
		t.Fatalf("right password = %d, want it to log in", rec.Code)
	}
	for i := range maxFailuresPerIP {
		if rec := e.tryLogin("wrong", "192.0.2.7"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d after the reset = %d, want 401", i+1, rec.Code)
		}
	}
}

func TestIPv6ClientsAreGroupedBy64(t *testing.T) {
	e := newWebEnv(t)
	for i := range maxFailuresPerIP {
		e.tryLogin("wrong", fmt.Sprintf("2001:db8:1:2::%x", i+1)) // all in one /64
	}
	for ip, want := range map[string]int{
		"2001:db8:1:2:ffff::9": http.StatusTooManyRequests,
		"2001:db8:1:3::1":      http.StatusSeeOther, // the next /64
		"::ffff:192.0.2.1":     http.StatusSeeOther,
	} {
		if rec := e.tryLogin(testPassword, ip); rec.Code != want {
			t.Errorf("%s = %d, want %d", ip, rec.Code, want)
		}
	}
}

func TestLoginsBehindATrustedProxyAreRateLimitedPerForwardedClient(t *testing.T) {
	e := newWebEnv(t)
	e.web.trustedProxies = []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")}
	login := func(password, forwardedFor string) int {
		return e.serve(request{
			method: http.MethodPost, path: "/login", form: url.Values{"password": {password}},
			ip: "172.18.0.2", header: map[string]string{"X-Forwarded-For": forwardedFor},
		}).Code
	}
	for i := range maxFailuresPerIP {
		// The client writes a different address to the left each time; the proxy appends the real one.
		if code := login("wrong", fmt.Sprintf("6.6.6.%d, 198.51.100.7", i)); code != http.StatusUnauthorized {
			t.Fatalf("failure %d = %d, want 401", i+1, code)
		}
	}
	if code := login(testPassword, "6.6.6.99, 198.51.100.7"); code != http.StatusTooManyRequests {
		t.Errorf("the blocked client = %d, want 429", code)
	}
	if code := login(testPassword, "198.51.100.8"); code != http.StatusSeeOther {
		t.Errorf("another client behind the same proxy = %d, want it to log in", code)
	}
}

func TestParallelWrongGuessesAreCountedBeforeTheyAreChecked(t *testing.T) {
	e := newWebEnv(t)
	const guesses = 30
	codes := make(chan int, guesses)
	var wg sync.WaitGroup
	for range guesses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- e.tryLogin("wrong", "192.0.2.7").Code
		}()
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	if counts[http.StatusUnauthorized] != maxFailuresPerIP || counts[http.StatusTooManyRequests] != guesses-maxFailuresPerIP {
		t.Errorf("answers = %v, want %d checked (401) and the rest refused (429)", counts, maxFailuresPerIP)
	}
}

func TestStalledLoginBodiesDoNotHoldThePasswordChecks(t *testing.T) {
	e := newWebEnv(t)
	// Two clients start a login and never send the body; there are 2 bcrypt slots.
	var stalled sync.WaitGroup
	var bodies []*io.PipeWriter
	for i := range 2 {
		body, writer := io.Pipe()
		bodies = append(bodies, writer)
		r := httptest.NewRequest(http.MethodPost, "/login", body)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", 20+i)
		stalled.Add(1)
		go func() {
			defer stalled.Done()
			e.mux.ServeHTTP(httptest.NewRecorder(), r)
		}()
	}
	time.Sleep(100 * time.Millisecond) // let them reach the handler

	done := make(chan int, 1)
	go func() { done <- e.tryLogin(testPassword, "192.0.2.30").Code }()
	timedOut := false
	select {
	case code := <-done:
		if code != http.StatusSeeOther {
			t.Errorf("login next to stalled ones = %d, want a redirect", code)
		}
	case <-time.After(2 * time.Second):
		timedOut = true
		t.Error("a login waited for the stalled ones")
	}
	for _, writer := range bodies {
		writer.CloseWithError(io.ErrUnexpectedEOF)
	}
	stalled.Wait()
	if timedOut {
		<-done
	}
}

func TestChangingThePasswordEndsOldSessions(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	hash, err := bcrypt.GenerateFromPassword([]byte("new password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	e.inTx(func(tx *store.Tx) error { return tx.SetPasswordHash(string(hash)) }) // what set-password does

	wantRedirect(t, e.get("/"), "/login")
	if rec := e.tryLogin(testPassword, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("the old password = %d, want 401", rec.Code)
	}
	if rec := e.tryLogin("new password", ""); rec.Code != http.StatusSeeOther {
		t.Errorf("the new password = %d, want it to log in", rec.Code)
	}
}

func TestPagesAreNeverCached(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	for _, path := range []string{"/", "/login"} {
		if got := e.get(path).Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s: Cache-Control = %q, want no-store", path, got)
		}
	}
}

func TestPagesAndStaticFilesAreNotSniffed(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	for _, path := range []string{"/", "/login", "/static/app.js", "/static/icons.svg", "/sw.js", "/manifest.webmanifest"} {
		if got := e.get(path).Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("GET %s: X-Content-Type-Options = %q, want nosniff", path, got)
		}
	}
}

func TestATemplateErrorGivesACleanServerError(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.expectServerError = true
	e.web.pages["overview"] = template.Must(template.New("layout").Parse("half a page {{.NoSuchField}}"))

	rec := e.get("/")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "half a page") {
		t.Errorf("GET / = %d %q, want a plain 500 without the part of the page rendered so far", rec.Code, rec.Body)
	}
	if !strings.Contains(e.logs.String(), "render") {
		t.Errorf("the failure was not logged: %q", e.logs.String())
	}
	e.logs.Reset()
}

func TestLogoutEndsTheSession(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	rec := e.post("/logout", url.Values{})
	wantRedirect(t, rec, "/login")
	if cookies := rec.Result().Cookies(); len(cookies) != 1 || cookies[0].MaxAge >= 0 {
		t.Errorf("logout cookies = %v, want the session cookie deleted", cookies)
	}
	wantRedirect(t, e.get("/"), "/login") // the old cookie is dead on the server too
}

func TestPostNeedsTheSessionsCSRFToken(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	for name, form := range map[string]url.Values{
		"missing": {},
		"wrong":   {"csrf": {e.csrf + "x"}},
		"empty":   {"csrf": {""}},
	} {
		rec := e.serve(request{method: http.MethodPost, path: "/logout", form: form})
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s token: logout = %d, want 403", name, rec.Code)
		}
	}
	if rec := e.get("/"); rec.Code != http.StatusOK {
		t.Errorf("the session ended by a refused logout: overview = %d", rec.Code)
	}
}

func TestPostFromAForeignOriginIsRefused(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	for origin, want := range map[string]int{
		"https://evil.example":   http.StatusForbidden,
		"null":                   http.StatusForbidden,
		"https://example.com":    http.StatusSeeOther, // httptest's host
		"https://example.com:99": http.StatusForbidden,
	} {
		form := url.Values{"csrf": {e.csrf}}
		rec := e.serve(request{method: http.MethodPost, path: "/logout", form: form, header: map[string]string{"Origin": origin}})
		if rec.Code != want {
			t.Errorf("Origin %q: logout = %d, want %d", origin, rec.Code, want)
		}
		if want == http.StatusSeeOther {
			e.logIn() // that one logged out
		}
	}

	rec := e.serve(request{
		method: http.MethodPost, path: "/login", form: url.Values{"password": {testPassword}},
		header: map[string]string{"Origin": "https://evil.example"},
	})
	if rec.Code != http.StatusForbidden || len(rec.Result().Cookies()) != 0 {
		t.Errorf("login from a foreign origin = %d, want 403 and no cookie", rec.Code)
	}
}

func TestSessionsExpireAfter30IdleDays(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	e.now = e.now.Add(sessionIdleLimit - time.Hour)
	if rec := e.get("/"); rec.Code != http.StatusOK {
		t.Fatalf("29 days on = %d, want 200", rec.Code)
	}
	e.now = e.now.Add(sessionIdleLimit - time.Hour) // the visit renewed it
	if rec := e.get("/"); rec.Code != http.StatusOK {
		t.Fatalf("29 days after the last visit = %d, want 200", rec.Code)
	}
	e.now = e.now.Add(sessionIdleLimit + time.Hour)
	wantRedirect(t, e.get("/"), "/login")
}
