package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"strings"
	"testing"
)

type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

type manifest struct {
	Name       string         `json:"name"`
	StartURL   string         `json:"start_url"`
	Display    string         `json:"display"`
	ThemeColor string         `json:"theme_color"`
	Icons      []manifestIcon `json:"icons"`
}

func TestManifestMakesTheAppInstallable(t *testing.T) {
	e := newWebEnv(t) // nobody is logged in: the browser fetches the manifest without the session
	rec := e.get("/manifest.webmanifest")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("manifest = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var got manifest
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "Screen Time" || got.StartURL != "/" || got.Display != "standalone" || got.ThemeColor == "" {
		t.Errorf("manifest = %+v", got)
	}

	purposes := map[string]bool{}
	for _, icon := range got.Icons {
		purposes[icon.Purpose] = true
		iconResponse := e.get(icon.Src)
		if iconResponse.Code != http.StatusOK || iconResponse.Header().Get("Content-Type") != icon.Type {
			t.Errorf("icon %s = %d %q, want type %q", icon.Src, iconResponse.Code, iconResponse.Header().Get("Content-Type"), icon.Type)
			continue
		}
		config, err := png.DecodeConfig(bytes.NewReader(iconResponse.Body.Bytes()))
		if err != nil {
			t.Errorf("icon %s: %v", icon.Src, err)
			continue
		}
		if size := fmt.Sprintf("%dx%d", config.Width, config.Height); size != icon.Sizes {
			t.Errorf("icon %s is %s, the manifest says %s", icon.Src, size, icon.Sizes)
		}
	}
	if !purposes["any"] || !purposes["maskable"] {
		t.Errorf("icon purposes = %v, want any and maskable", purposes)
	}
}

func TestServiceWorkerIsServedFromTheRoot(t *testing.T) {
	e := newWebEnv(t)
	rec := e.get("/sw.js")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("sw.js = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("Cache-Control = %q, a new worker must be picked up at once", rec.Header().Get("Cache-Control"))
	}
	for _, handled := range []string{"'push'", "'notificationclick'"} {
		if !strings.Contains(rec.Body.String(), handled) {
			t.Errorf("sw.js does not handle %s", handled)
		}
	}
}

func TestOnlyTheAppFilesAreServed(t *testing.T) {
	e := newWebEnv(t)
	for _, path := range []string{"/static/nothing.png", "/static/", "/static/..%2Fweb.go", "/static/%2e%2e%2fweb.go"} {
		if rec := e.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestVersionedStaticFilesAreCachedForever(t *testing.T) {
	e := newWebEnv(t)
	entries, err := staticFS.ReadDir("static/vendor")
	if err != nil || len(entries) != 1 {
		t.Fatalf("static/vendor = %v, %v; want one vendored version", entries, err)
	}
	css := e.get("/static/vendor/" + entries[0].Name() + "/beer.min.css")
	if css.Code != http.StatusOK || css.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("beer.min.css = %d %q", css.Code, css.Header().Get("Content-Type"))
	}
	if got := css.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control of the vendored CSS = %q", got)
	}
	if got := e.get("/static/icons.svg").Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control of an unversioned file = %q, want no-cache", got)
	}
}

// Nothing may load from outside at run time: the vendored CSS names no address, and its licence
// is shipped with it.
func TestVendoredCSSLoadsNothingFromOutside(t *testing.T) {
	entries, err := staticFS.ReadDir("static/vendor")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		css, err := staticFS.ReadFile("static/vendor/" + entry.Name() + "/beer.min.css")
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(css, []byte("://")) {
			t.Errorf("%s names an outside address", entry.Name())
		}
		if _, err := staticFS.ReadFile("static/vendor/" + entry.Name() + "/LICENSE.txt"); err != nil {
			t.Errorf("%s has no licence: %v", entry.Name(), err)
		}
	}
}

func TestPagesLinkTheManifestAndTheHomeScreenIcon(t *testing.T) {
	e := newWebEnv(t)
	page := e.get("/login").Body.String()
	for _, want := range []string{`<link rel="manifest" href="/manifest.webmanifest">`, `<link rel="apple-touch-icon" href="/static/apple-touch-icon.png">`} {
		if !strings.Contains(page, want) {
			t.Errorf("login page lacks %s", want)
		}
	}
}
