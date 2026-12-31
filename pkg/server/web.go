package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"html/template"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/screentime/pkg/store"
)

//go:embed templates/*.html
var templateFS embed.FS

const (
	sessionCookie  = "screentime_session"
	maxRequestBody = 1 << 20
)

// Web is the parents' web page (design/server.md): server-rendered HTML behind one master
// password.
type Web struct {
	store       *store.Store
	location    *time.Location
	now         func() time.Time
	fingerprint string // of the server certificate, shown when a computer is added
	pusher      *Pusher

	sessions *sessions
	limiter  *loginLimiter
	// trustedProxies are the reverse proxies whose X-Forwarded-For header names the client.
	trustedProxies []netip.Prefix
	bcryptSlots    chan struct{}
	pages          map[string]*template.Template
}

// NewWeb makes the web page. Times are shown in location. Requests from trustedProxies are
// attributed to the client in their X-Forwarded-For header (see clientAddr).
func NewWeb(db *store.Store, location *time.Location, now func() time.Time, fingerprint string, pusher *Pusher, trustedProxies []netip.Prefix) *Web {
	w := &Web{
		store:          db,
		location:       location,
		now:            now,
		fingerprint:    fingerprint,
		pusher:         pusher,
		sessions:       newSessions(),
		limiter:        newLoginLimiter(),
		trustedProxies: trustedProxies,
		bcryptSlots:    make(chan struct{}, maxParallelBcrypt),
		pages:          map[string]*template.Template{},
	}
	for _, name := range []string{"login", "setup", "overview", "child", "review", "computers", "computer", "computer_added", "settings"} {
		w.pages[name] = template.Must(template.New("").Funcs(templateFuncs).ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html"))
	}
	return w
}

// templateFuncs are what the templates may call.
var templateFuncs = template.FuncMap{
	// args makes the data of a sub-template from name and value pairs.
	"args": func(pairs ...any) map[string]any {
		data := make(map[string]any, len(pairs)/2)
		for i := 0; i+1 < len(pairs); i += 2 {
			data[pairs[i].(string)] = pairs[i+1]
		}
		return data
	},
}

// Register mounts the pages on mux.
func (w *Web) Register(mux *http.ServeMux) {
	registerStatic(mux)
	mux.HandleFunc("GET /login", w.public(w.showLogin))
	mux.HandleFunc("POST /login", w.public(w.login))
	mux.HandleFunc("POST /logout", w.authenticated(w.logout))
	mux.HandleFunc("GET /{$}", w.authenticated(w.overview))
	mux.HandleFunc("POST /children", w.authenticated(w.addChild))
	mux.HandleFunc("GET /children/{id}", w.authenticated(w.showChildTab(tabStatistics)))
	mux.HandleFunc("GET /children/{id}/rules", w.authenticated(w.showChildTab(tabRules)))
	mux.HandleFunc("GET /children/{id}/statistics", w.authenticated(redirectToProfile))
	mux.HandleFunc("POST /children/{id}", w.authenticated(w.editChild))
	mux.HandleFunc("POST /children/{id}/extra-minutes", w.authenticated(w.addMinutes))
	mux.HandleFunc("POST /children/{id}/statistics", w.authenticated(w.setStatistics))
	mux.HandleFunc("POST /children/{id}/command", w.authenticated(w.commandChild))
	mux.HandleFunc("POST /children/{id}/grant", w.authenticated(w.grantChild))
	mux.HandleFunc("POST /children/{id}/grant/end", w.authenticated(w.endGrant))
	mux.HandleFunc("POST /children/{id}/request/deny", w.authenticated(w.denyRequest))
	mux.HandleFunc("GET /settings", w.authenticated(w.showSettings))
	mux.HandleFunc("POST /settings", w.authenticated(w.saveSettings))
	mux.HandleFunc("POST /push/subscribe", w.authenticated(w.subscribePush))
	mux.HandleFunc("POST /push/test", w.authenticated(w.testPush))
	mux.HandleFunc("POST /push/{id}", w.authenticated(w.editPushDevice))
	mux.HandleFunc("POST /push/{id}/remove", w.authenticated(w.removePushDevice))
	mux.HandleFunc("GET /computers", w.authenticated(w.computers))
	mux.HandleFunc("GET /computers/{id}", w.authenticated(w.showComputer))
	mux.HandleFunc("POST /computers", w.authenticated(w.addComputer))
	mux.HandleFunc("POST /computers/{id}/logins", w.authenticated(w.linkLogin))
	mux.HandleFunc("POST /computers/{id}/mode", w.authenticated(w.setMode))
	mux.HandleFunc("POST /computers/{id}/remove", w.authenticated(w.removeComputer))
	mux.HandleFunc("POST /logins/{id}/unlink", w.authenticated(w.unlinkLogin))
}

// page is what every template gets; a page's own data embeds it.
type page struct {
	Title    string
	CSRF     string
	LoggedIn bool
	// Section is the destination of the navigation the page belongs to: overview, computers or settings.
	Section string
	Error   string
	// Flash says what the last action did; the snackbar shows it once.
	Flash string
}

// loggedInPage starts the data of a page for a logged-in parent. A page that is loaded takes the
// message the last action left for it, so a reload does not show it again.
func (w *Web) loggedInPage(r *http.Request, section, title, csrf string) page {
	data := page{Title: title, CSRF: csrf, LoggedIn: true, Section: section}
	if cookie, err := r.Cookie(sessionCookie); err == nil && r.Method == http.MethodGet {
		data.Flash = w.sessions.takeFlash(cookie.Value)
	}
	return data
}

// redirectWithFlash answers a POST with a redirect to location, where the snackbar says what
// the POST did.
func (w *Web) redirectWithFlash(rw http.ResponseWriter, r *http.Request, location, message string) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		w.sessions.setFlash(cookie.Value, message)
	}
	http.Redirect(rw, r, location, http.StatusSeeOther)
}

// render writes a page. It is built in a buffer first, so a template error gives a clean 500
// instead of half a page. Pages are never cached: after logout, Back must not show them.
func (w *Web) render(rw http.ResponseWriter, status int, name string, data any) {
	var body bytes.Buffer
	if err := w.pages[name].ExecuteTemplate(&body, "layout", data); err != nil {
		log.Error().Err(err).Str("page", name).Msg("render")
		http.Error(rw, "internal error", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.WriteHeader(status)
	_, _ = body.WriteTo(rw)
}

// pathID reads the {id} of the path and answers 404 itself if it is no number.
func pathID(rw http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(rw, r)
		return 0, false
	}
	return id, true
}

// fail answers a request that failed: 404 if something it names does not exist, else 500.
func (w *Web) fail(rw http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(rw, r)
		return
	}
	log.Error().Err(err).Str("path", r.URL.Path).Msg("web request failed")
	http.Error(rw, "internal error", http.StatusInternalServerError)
}

// refusePostFromElsewhere answers a POST whose Origin header, if there is one, names another
// host, and says whether it did.
func refusePostFromElsewhere(rw http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host != r.Host {
		http.Error(rw, "foreign origin", http.StatusForbidden)
		return true
	}
	return false
}

// contentSecurityPolicy lets a page load only its own files. Beer CSS, theme.css and our scripts
// need no inline style or script, which is what makes this strict policy possible: keep it so.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; manifest-src 'self'; worker-src 'self'; frame-ancestors 'none'; base-uri 'none'; " +
	"form-action 'self'; object-src 'none'"

// setSecurityHeaders says how a browser must treat every answer of the web page, the errors and
// redirects too.
func setSecurityHeaders(header http.Header) {
	header.Set("Content-Security-Policy", contentSecurityPolicy)
	// Not no-referrer: with it browsers send "Origin: null" on form posts, which refusePostFromElsewhere
	// rightly refuses. Nothing links out, so same-origin leaks no more.
	header.Set("Referrer-Policy", "same-origin")
	header.Set("X-Frame-Options", "DENY")
	header.Set("X-Content-Type-Options", "nosniff")
}

// public wraps a page that needs no login, such as the login form, and gives it the current
// password hash. While no password is set the whole web page is just the note on how to set one.
func (w *Web) public(next func(rw http.ResponseWriter, r *http.Request, passwordHash string)) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(rw.Header())
		hash, err := w.passwordHash(r.Context())
		if err != nil {
			w.fail(rw, r, err)
			return
		}
		if hash == "" {
			w.render(rw, http.StatusServiceUnavailable, "setup", page{Title: "Set a password"})
			return
		}
		if refusePostFromElsewhere(rw, r) {
			return
		}
		r.Body = http.MaxBytesReader(rw, r.Body, maxRequestBody)
		next(rw, r, hash)
	}
}

func (w *Web) passwordHash(ctx context.Context) (hash string, err error) {
	err = w.store.InTx(ctx, func(tx *store.Tx) error {
		hash, err = tx.PasswordHash()
		return err
	})
	return hash, err
}

// authenticated wraps a page that needs a session. A POST also needs the session's CSRF token.
func (w *Web) authenticated(next func(rw http.ResponseWriter, r *http.Request, csrf string)) http.HandlerFunc {
	return w.public(func(rw http.ResponseWriter, r *http.Request, passwordHash string) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			http.Redirect(rw, r, "/login", http.StatusSeeOther)
			return
		}
		csrf, ok := w.sessions.use(cookie.Value, passwordHash, w.now())
		if !ok {
			http.Redirect(rw, r, "/login", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost && subtle.ConstantTimeCompare([]byte(r.PostFormValue("csrf")), []byte(csrf)) != 1 {
			http.Error(rw, "bad CSRF token", http.StatusForbidden)
			return
		}
		next(rw, r, csrf)
	})
}

func (w *Web) showLogin(rw http.ResponseWriter, r *http.Request, _ string) {
	w.render(rw, http.StatusOK, "login", page{Title: "Log in"})
}

func (w *Web) login(rw http.ResponseWriter, r *http.Request, passwordHash string) {
	now := w.now()
	client := clientKey(clientAddr(r, w.trustedProxies))
	// Read the (size-capped) form first: a client that sends its body slowly must not hold a
	// bcrypt slot while it does.
	password := r.PostFormValue("password")
	// The attempt is counted before the password is checked, so parallel guesses cannot all pass
	// the limit before the first failure is noted. Only a right password gives it back.
	if !w.limiter.reserve(client, now) {
		w.render(rw, http.StatusTooManyRequests, "login", page{Title: "Log in", Error: "Too many failed attempts. Try again later."})
		return
	}
	// bcrypt is made to be slow; running only a few at a time keeps a flood of logins from
	// taking the CPU from the Poll answers.
	select {
	case w.bcryptSlots <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password))
	<-w.bcryptSlots
	if err != nil {
		w.render(rw, http.StatusUnauthorized, "login", page{Title: "Log in", Error: "Wrong password."})
		return
	}
	w.limiter.forgive(client)
	id, err := w.sessions.start(now, passwordHash)
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	http.SetCookie(rw, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		MaxAge:   int(sessionIdleLimit / time.Second),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

func (w *Web) logout(rw http.ResponseWriter, r *http.Request, _ string) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		w.sessions.end(cookie.Value)
	}
	http.SetCookie(rw, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(rw, r, "/login", http.StatusSeeOther)
}
