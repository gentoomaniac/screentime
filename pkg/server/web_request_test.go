package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// askForTime puts a pending request of Anna's into the store, made a minute ago.
func (e *webEnv) askForTime(id string, spanMinutes int, note string) store.TimeRequest {
	e.t.Helper()
	request := store.TimeRequest{ID: id, SpanMinutes: spanMinutes, Note: note, Made: e.now.Add(-time.Minute), State: store.RequestPending}
	e.inTx(func(tx *store.Tx) error {
		_, err := tx.OfferRequest(e.anna.ID, request, e.now)
		return err
	})
	return request
}

func TestPagesShowAPendingRequestEscaped(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 60, "finishing <b>homework</b>")

	asks := map[string]string{
		"/":           "<strong>Anna</strong> asks for 1 hour · finishing &lt;b&gt;homework&lt;/b&gt; · <small>Tue 11:59</small>",
		e.childPath(): "Anna asks for 1 hour: finishing &lt;b&gt;homework&lt;/b&gt; <small>(made Tue 11:59)</small>",
	}
	for path, asked := range asks {
		page := e.get(path).Body.String()
		for _, want := range []string{
			asked,
			`href="/children/1?approve=r1"`,
			`action="/children/1/request/deny"`, `name="request" value="r1"`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("GET %s lacks %q:\n%s", path, want, page)
			}
		}
		if strings.Contains(page, "<b>homework</b>") {
			t.Errorf("GET %s shows the note unescaped", path)
		}
	}
}

func TestPagesShowNoRequestOnceAnswered(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 15, "")
	wantRedirect(t, e.post(e.childPath()+"/request/deny", url.Values{"request": {"r1"}}), e.childPath())
	for _, path := range []string{"/", e.childPath()} {
		if page := e.get(path).Body.String(); strings.Contains(page, "asks for") {
			t.Errorf("GET %s shows an answered request:\n%s", path, page)
		}
	}
}

func TestApproveShowsTheGrantFormWithTheAskedSpan(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 120, "")
	before := e.dump()

	page := e.get(e.childPath() + "?approve=r1").Body.String()
	for _, want := range []string{
		`action="/children/1/grant"`, `name="request" value="r1"`,
		`<input type="radio" name="span" value="120" checked>`, `<input type="radio" name="span" value="day">`,
		`name="counts" value="1" checked`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the approve page lacks %q:\n%s", want, page)
		}
	}
	for _, value := range []string{"15", "30", "60", "180"} {
		if !strings.Contains(page, `<input type="radio" name="span" value="`+value+`">`) {
			t.Errorf("the approve page lacks an unchosen span %s", value)
		}
	}

	// Opening it changes nothing, and a request that is not the pending one gets no form.
	if page := e.get(e.childPath() + "?approve=other").Body.String(); strings.Contains(page, `value="120" checked`) {
		t.Errorf("a form for a request that isn't pending:\n%s", page)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestApprovingSetsTheGrantAndMarksTheRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		asked       int
		form        url.Values
		wantUntil   func(now time.Time) time.Time
		wantGranted int
		wantCounts  bool
	}{
		"as asked":            {60, url.Values{"span": {"60"}, "counts": {"1"}}, func(now time.Time) time.Time { return now.Add(time.Hour) }, 60, true},
		"a shorter span":      {120, url.Values{"span": {"30"}, "counts": {"1"}}, func(now time.Time) time.Time { return now.Add(30 * time.Minute) }, 30, true},
		"not counting":        {60, url.Values{"span": {"60"}}, func(now time.Time) time.Time { return now.Add(time.Hour) }, 60, false},
		"the rest of the day": {0, url.Values{"span": {"day"}, "counts": {"1"}}, func(time.Time) time.Time { return time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC) }, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWebEnv(t)
			e.logIn()
			asked := e.askForTime("r1", tc.asked, "please")
			tc.form.Set("request", "r1")
			want := e.dump()

			wantRedirect(t, e.post(e.childPath()+"/grant", tc.form), e.childPath())

			asked.State, asked.GrantedMinutes, asked.Answered = store.RequestApproved, tc.wantGranted, e.now
			want.Requests = map[string]store.TimeRequest{"Anna": asked}
			want.Grants = map[string]rules.Grant{"Anna": {Until: tc.wantUntil(e.now), Counts: tc.wantCounts}}
			want.GrantHistory = map[string][]store.GrantRecord{"Anna": {{From: e.now, Until: tc.wantUntil(e.now), Counts: tc.wantCounts, RequestID: "r1"}}}
			if diff := cmp.Diff(want, e.dump()); diff != "" {
				t.Errorf("store after approving (-want +got):\n%s", diff)
			}
		})
	}
}

func TestApprovingARequestThatIsGoneChangesNothing(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 60, "")
	e.inTx(func(tx *store.Tx) error {
		_, err := tx.OfferRequest(e.anna.ID, store.TimeRequest{ID: "r2", SpanMinutes: 15, Made: e.now}, e.now)
		return err
	})
	before := e.dump()

	rec := e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}, "request": {"r1"}})

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "answered or replaced already") {
		t.Errorf("approving a replaced request = %d, want 400 with the message; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestDenyMarksTheRequestAndOnlyOnce(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	asked := e.askForTime("r1", 30, "pretty please")

	wantRedirect(t, e.post(e.childPath()+"/request/deny", url.Values{"request": {"r1"}}), e.childPath())
	want := e.dump()
	asked.State, asked.Answered = store.RequestDenied, e.now
	if diff := cmp.Diff(map[string]store.TimeRequest{"Anna": asked}, want.Requests); diff != "" {
		t.Errorf("requests after denying (-want +got):\n%s", diff)
	}
	if len(want.Grants) != 0 {
		t.Errorf("denying made grants %v", want.Grants)
	}

	rec := e.post(e.childPath()+"/request/deny", url.Values{"request": {"r1"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "answered or replaced already") {
		t.Errorf("denying twice = %d, want 400 with the message", rec.Code)
	}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store changed by the second deny (-before +after):\n%s", diff)
	}
}

func TestDenyNeedsTheCSRFToken(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 30, "")
	before := e.dump()

	rec := e.serve(request{method: http.MethodPost, path: e.childPath() + "/request/deny", form: url.Values{"request": {"r1"}}})

	if rec.Code != http.StatusForbidden {
		t.Errorf("deny without a token = %d, want 403", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestSpanLabels(t *testing.T) {
	for minutes, want := range map[int]string{0: "the rest of the day", 15: "15 min", 30: "30 min", 60: "1 hour", 120: "2 hours", 180: "3 hours", 90: "90 min"} {
		if got := spanLabel(minutes); got != want {
			t.Errorf("spanLabel(%d) = %q, want %q", minutes, got, want)
		}
	}
}
