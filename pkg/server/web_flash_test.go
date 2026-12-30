package server

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/gentoomaniac/screentime/pkg/store"
)

var snackbarPattern = regexp.MustCompile(`<div class="snackbar[^"]*" id="snackbar" role="status">([^<]*)</div>`)

// snackbarOf is the message the page shows in its snackbar, "" if there is none.
func snackbarOf(page string) string {
	found := snackbarPattern.FindStringSubmatch(page)
	if found == nil {
		return ""
	}
	return html.UnescapeString(found[1])
}

// feedbackAfter follows the redirect that answers a POST and returns the snackbar message on the
// page it leads to. A second visit must not show it again.
func (e *webEnv) feedbackAfter(rec *httptest.ResponseRecorder) string {
	e.t.Helper()
	if rec.Code != http.StatusSeeOther {
		e.t.Fatalf("response = %d, want a redirect; body: %s", rec.Code, rec.Body)
	}
	location := rec.Header().Get("Location")
	message := snackbarOf(e.get(location).Body.String())
	if again := snackbarOf(e.get(location).Body.String()); again != "" {
		e.t.Errorf("%s shows %q a second time", location, again)
	}
	return message
}

func TestFeedbackIsShownOnceAfterAPost(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	if got := snackbarOf(e.get(e.childPath()).Body.String()); got != "" {
		t.Fatalf("snackbar before anything happened = %q", got)
	}

	rec := e.post(e.childPath()+"/extra-minutes", url.Values{"minutes": {"30"}})

	want := "Added 30 minutes to Anna's shared time for this budget day"
	if got := e.feedbackAfter(rec); got != want {
		t.Errorf("feedback = %q, want %q", got, want)
	}
}

func TestFeedbackSaysWhatEachActionDid(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")
	login := e.link("Anna", "desktop", 1000, nil)
	e.askForTime("r1", 60, "")
	_, phone := e.addDevice(newPushService(t), "/phone", store.PushKindRequests)
	devicePath := "/push/" + strconv.FormatInt(phone.ID, 10)

	for _, test := range []struct {
		name string
		path string
		form url.Values
		want string
	}{
		{"rules", e.childPath(), e.annasForm(), "Saved Anna's rules"},
		{"unlock counting", e.childPath() + "/grant", url.Values{"span": {"60"}, "counts": {"1"}}, "Unlocked Anna until 13:00 (counts toward the limit)"},
		{"unlock not counting", e.childPath() + "/grant", url.Values{"span": {"15"}}, "Unlocked Anna until 12:15 (doesn't count toward the limit)"},
		{"unlock for the rest of the day", e.childPath() + "/grant", url.Values{"span": {"day"}, "counts": {"1"}}, "Unlocked Anna until Wed 00:00 (counts toward the limit)"},
		{"end the unlock", e.childPath() + "/grant/end", url.Values{}, "Ended Anna's unlock"},
		{"approve", e.childPath() + "/grant", url.Values{"span": {"60"}, "counts": {"1"}, "request": {"r1"}}, "Approved Anna's request: unlocked until 13:00 (counts toward the limit)"},
		{"deny", e.childPath() + "/request/deny", url.Values{"request": {"r2"}}, "Denied Anna's request"},
		{"lock", e.childPath() + "/command", url.Values{"command": {"lock"}}, "Lock queued for Anna; delivered when the computer next checks in"},
		{"logout", e.childPath() + "/command", url.Values{"command": {"logout"}}, "Logout queued for Anna; delivered when the computer next checks in"},
		{"statistics off", e.childPath() + "/statistics", url.Values{"statistics": {"off"}}, "Turned statistics off for Anna and deleted their older history"},
		{"statistics on", e.childPath() + "/statistics", url.Values{"statistics": {"on"}}, "Turned statistics on for Anna"},
		{"settings", "/settings", url.Values{"retention": {"2y"}}, "Saved how long the history is kept"},
		{"rename a device", devicePath, url.Values{"name": {"Dad's phone"}}, "Saved the notification settings of Dad's phone"},
		{"remove a device", devicePath + "/remove", url.Values{}, "Removed the device from the notifications"},
		{"test notification", "/push/test", url.Values{}, "Test sent to every device; it can take a few seconds to arrive"},
		{"link a login", fmt.Sprintf("/computers/%d/logins", computer.ID), url.Values{"uid": {"1001"}, "child": {"Anna"}}, "Linked uid 1001 on desktop to Anna"},
		{"unlink a login", fmt.Sprintf("/logins/%d/unlink", login.ID), url.Values{}, "Unlinked the login; its used minutes are forgotten"},
		{"remove a computer", fmt.Sprintf("/computers/%d/remove", computer.ID), url.Values{}, "Removed the computer and its logins"},
		{"add a child", "/children", url.Values{"name": {"Ben"}}, "Added Ben"},
	} {
		if test.name == "deny" {
			e.askForTime("r2", 30, "")
		}
		if got := e.feedbackAfter(e.post(test.path, test.form)); got != test.want {
			t.Errorf("%s: feedback = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestFeedbackIsEscaped(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	name := `<img src=x onerror=alert(1)>`
	rec := e.post("/children", url.Values{"name": {name}})

	page := e.get(rec.Header().Get("Location")).Body.String()

	if got := snackbarOf(page); got != "Added "+name {
		t.Errorf("snackbar = %q, want the name as text", got)
	}
	if regexp.MustCompile(`<img src=x`).MatchString(page) {
		t.Error("the page holds the name as markup")
	}
}

func TestFeedbackBelongsToTheSessionThatActed(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	mothers := e.cookie
	rec := e.tryLogin(testPassword, "")
	fathers := rec.Result().Cookies()[0].Name + "=" + rec.Result().Cookies()[0].Value

	e.post(e.childPath()+"/extra-minutes", url.Values{"minutes": {"30"}})

	other := e.serve(request{method: http.MethodGet, path: e.childPath(), header: map[string]string{"Cookie": fathers}})
	if got := snackbarOf(other.Body.String()); got != "" {
		t.Errorf("the other session sees %q", got)
	}
	e.cookie = mothers
	if got := snackbarOf(e.get(e.childPath()).Body.String()); got == "" {
		t.Error("the session that acted lost its feedback")
	}
}

func TestARefusedPostGivesNoFeedback(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	rec := e.post(e.childPath()+"/extra-minutes", url.Values{"minutes": {"0"}})

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if got := snackbarOf(e.get(e.childPath()).Body.String()); got != "" {
		t.Errorf("snackbar after a refused post = %q", got)
	}
}

func TestGrantFeedbackNamesTheDayWhenItEndsAnotherDay(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.now = time.Date(2026, 12, 29, 23, 30, 0, 0, time.UTC)

	got := e.feedbackAfter(e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}}))

	if want := "Unlocked Anna until Wed 00:30 (counts toward the limit)"; got != want {
		t.Errorf("feedback = %q, want %q", got, want)
	}
}
