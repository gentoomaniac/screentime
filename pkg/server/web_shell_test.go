package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var (
	staticReference  = regexp.MustCompile(`(?:href|src)="(/static/[^"#]*)`)
	outsideReference = regexp.MustCompile(`(?:href|src|action)="(?:https?:)?//|url\((?:https?:)?//`)
)

// shellPages are one page of every kind, logged in.
func (e *webEnv) shellPages() map[string]string {
	e.t.Helper()
	pages := map[string]string{}
	for _, path := range []string{"/", "/computers", "/settings", e.childPath()} {
		pages[path] = e.get(path).Body.String()
	}
	return pages
}

func TestEveryPageLinksStaticFilesThatExist(t *testing.T) {
	e := newWebEnv(t)
	login := e.get("/login").Body.String()
	e.logIn()
	pages := e.shellPages()
	pages["/login"] = login

	for path, page := range pages {
		references := staticReference.FindAllStringSubmatch(page, -1)
		if len(references) == 0 {
			t.Errorf("%s links no static file", path)
		}
		for _, reference := range references {
			if rec := e.get(reference[1]); rec.Code != http.StatusOK {
				t.Errorf("%s links %s, which answers %d", path, reference[1], rec.Code)
			}
		}
	}
}

func TestNoPageLoadsAnythingFromOutside(t *testing.T) {
	e := newWebEnv(t)
	login := e.get("/login").Body.String()
	e.logIn()
	pages := e.shellPages()
	pages["/login"] = login

	for path, page := range pages {
		if found := outsideReference.FindString(page); found != "" {
			t.Errorf("%s loads from outside: %s", path, found)
		}
	}
}

func TestNavigationMarksTheCurrentDestination(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	pages := e.shellPages()

	for path, wantCurrent := range map[string]string{"/": "/", "/computers": "/computers", "/settings": "/settings", e.childPath(): "/"} {
		current := regexp.MustCompile(`<a href="(/[a-z]*)" aria-current="page">`).FindAllStringSubmatch(pages[path], -1)
		if len(current) != 1 || current[0][1] != wantCurrent {
			t.Errorf("%s marks %v as current, want only %s", path, current, wantCurrent)
		}
	}
}

func TestPagesBeforeLoginHaveNoNavigation(t *testing.T) {
	e := newWebEnv(t)
	if page := e.get("/login").Body.String(); strings.Contains(page, `class="app-nav"`) {
		t.Error("the login page has the navigation")
	}
}

func TestSigningOutIsInSettingsAndNotInTheNavigation(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	pages := e.shellPages()

	for path, page := range pages {
		hasSignOut := strings.Contains(page, "Sign out of parent page")
		if wantSignOut := path == "/settings"; hasSignOut != wantSignOut {
			t.Errorf("%s: sign out offered = %v, want %v", path, hasSignOut, wantSignOut)
		}
	}
	if !strings.Contains(pages["/settings"], `<form method="post" action="/logout">`) {
		t.Error("settings has no form to sign out")
	}
}

func TestSettingsOffersTheThemeChoice(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	page := e.get("/settings").Body.String()
	for _, value := range []string{"system", "light", "dark"} {
		if !strings.Contains(page, `name="theme" value="`+value+`"`) {
			t.Errorf("settings lacks the theme choice %q", value)
		}
	}
	// Before first paint: a blocking script, not deferred, ahead of all content.
	script := strings.Index(page, `<script src="/static/theme.js"></script>`)
	if script < 0 || script > strings.Index(page, "<header") {
		t.Error("theme.js is not a blocking script ahead of the page content")
	}
}

func TestManifestColoursFollowTheTheme(t *testing.T) {
	e := newWebEnv(t)
	body := e.get("/manifest.webmanifest").Body.String()
	if !strings.Contains(body, `"theme_color": "#006a6a"`) {
		t.Errorf("manifest = %s, want the teal as theme colour", body)
	}
}

func TestRefusedFormsShowTheErrorInMaterialColoursAndLinkItToTheField(t *testing.T) {
	e := newWebEnv(t)
	login := e.tryLogin("wrong", "").Body.String()
	e.logIn()
	overview := e.post("/children", url.Values{"name": {""}}).Body.String()
	computers := e.post("/computers", url.Values{"name": {""}}).Body.String()

	for path, page := range map[string]string{"/login": login, "/": overview, "/computers": computers} {
		if !strings.Contains(page, `<div class="error-container problems" id="page-error" role="alert">`) {
			t.Errorf("%s shows its error without the error container", path)
		}
		if strings.Contains(page, `class="error"`) {
			t.Errorf("%s still has Beer's solid error bar", path)
		}
	}
	for path, page := range map[string]string{"/login": login, "/": overview} {
		if !strings.Contains(page, `aria-invalid="true" aria-describedby="page-error"`) {
			t.Errorf("%s does not link its error to the field", path)
		}
	}
}
