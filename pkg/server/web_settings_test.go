package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/store"
)

func TestSettingsPageOffersTheRetentionsWithTheYearChosen(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	page := e.get("/settings").Body.String()

	for _, want := range []string{
		`<legend>Keep the history for</legend>`, `action="/settings"`, `name="retention" value="90d"> 90 days`, `name="retention" value="1y" checked> 1 year`,
		`name="retention" value="2y"> 2 years`, `name="retention" value="forever"> forever`, `href="/settings"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the settings page lacks %q:\n%s", want, page)
		}
	}
	if snackbarOf(page) != "" {
		t.Error("the settings page shows a message before anything was saved")
	}
}

func TestSettingsSavesTheRetention(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	want := e.dump()
	want.Retention = store.Retention2Years

	wantRedirect(t, e.post("/settings", url.Values{"retention": {"2y"}}), "/settings")

	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after saving (-want +got):\n%s", diff)
	}
	page := e.get("/settings").Body.String()
	for _, want := range []string{"Saved how long", `value="2y" checked`} {
		if !strings.Contains(page, want) {
			t.Errorf("the settings page lacks %q:\n%s", want, page)
		}
	}
}

func TestSettingsRefusesWhatItDoesNotOffer(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()

	rec := e.post("/settings", url.Values{"retention": {"a week"}})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown retention = %d, want 400", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestSettingsNeedALoginAndTheCSRFToken(t *testing.T) {
	e := newWebEnv(t)
	before := e.dump()
	wantRedirect(t, e.serve(request{method: http.MethodGet, path: "/settings"}), "/login")
	wantRedirect(t, e.serve(request{method: http.MethodPost, path: "/settings", form: url.Values{"retention": {"forever"}}}), "/login")

	e.logIn()
	rec := e.serve(request{method: http.MethodPost, path: "/settings", form: url.Values{"retention": {"forever"}}})

	if rec.Code != http.StatusForbidden {
		t.Errorf("saving without a token = %d, want 403", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}
