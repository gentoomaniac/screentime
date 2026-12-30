package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestEveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	want := map[string]string{
		"Content-Security-Policy": contentSecurityPolicy,
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
	}
	// A page, an error and the static files.
	for _, path := range []string{"/", "/computers", "/settings", "/login", "/children/999", "/children/x", "/static/app.js", "/static/icons.svg", "/sw.js"} {
		rec := e.get(path)
		for name, value := range want {
			if got := rec.Header().Get(name); got != value {
				t.Errorf("GET %s: %s = %q, want %q", path, name, got, value)
			}
		}
	}
	e.cookie = ""
	if got := e.get("/").Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
		t.Errorf("the redirect to the login has Content-Security-Policy %q", got)
	}
}

func TestThePolicyAllowsNoInlineCodeAndNoOtherOrigin(t *testing.T) {
	for _, loose := range []string{"'unsafe-inline'", "'unsafe-eval'", "http:", "https:", "*"} {
		if strings.Contains(contentSecurityPolicy, loose) {
			t.Errorf("the policy contains %s", loose)
		}
	}
}

func TestPagesNameTheirIconSoTheBrowserDoesNotAskForFaviconIco(t *testing.T) {
	e := newWebEnv(t)
	page := e.get("/login").Body.String()
	_, after, found := strings.Cut(page, `<link rel="icon"`)
	if !found {
		t.Fatalf("no icon link on the login page: %s", page)
	}
	href, _, _ := strings.Cut(strings.SplitN(after, `href="`, 2)[1], `"`)
	if rec := e.get(href); rec.Code != http.StatusOK {
		t.Errorf("the icon %s answers %d", href, rec.Code)
	}
}
