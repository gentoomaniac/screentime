package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// The push notification of a request opens this URL (see the poll answer), so it must be the review.
const reviewPath = "/children/1?approve=r1"

func TestReviewShowsTheRequestWithTheAskedSpanChosen(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 120, "finishing <b>homework</b>")
	before := e.dump()

	rec := e.get(reviewPath)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", reviewPath, rec.Code)
	}
	page := rec.Body.String()
	for _, want := range []string{
		`<h1>Review request</h1>`, `Anna asks for 2 hours`, `finishing &lt;b&gt;homework&lt;/b&gt;`, `Asked Tue 11:59`,
		`action="/children/1/grant"`, `name="request" value="r1"`,
		`name="span" value="120" data-end="14:00" checked autofocus>`,
		`name="span" value="15" data-end="12:15">`, `name="span" value="day" data-end="Wed 00:00">`,
		`name="counts" value="1" checked`,
		`Counts: lifts the time windows, but the time still comes off the budget.`,
		`Ends about <strong data-end-text>14:00</strong>.`,
		`<button class="quiet" formaction="/children/1/request/deny">Deny</button>`, `<button>Approve</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the review lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<b>homework</b>") || strings.Contains(page, "Replaces") || strings.Contains(page, "This request changed") {
		t.Errorf("the review shows the note unescaped, replaces an unlock or says the request changed:\n%s", page)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed by opening the review (-before +after):\n%s", diff)
	}
}

func TestReviewChoosesTheRestOfTheDayForSuchARequest(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 0, "")

	page := e.get(reviewPath).Body.String()

	for _, want := range []string{`Anna asks for the rest of the day`, `name="span" value="day" data-end="Wed 00:00" checked autofocus>`, `Ends about <strong data-end-text>Wed 00:00</strong>.`} {
		if !strings.Contains(page, want) {
			t.Errorf("the review lacks %q:\n%s", want, page)
		}
	}
}

func TestReviewNamesTheUnlockItReplaces(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.post(e.childPath()+"/grant", url.Values{"span": {"30"}})
	e.askForTime("r1", 60, "")

	page := e.get(reviewPath).Body.String()

	if want := "Replaces the current unlock (until 12:30)."; !strings.Contains(page, want) {
		t.Errorf("the review lacks %q:\n%s", want, page)
	}
}

func TestReviewWarnsThatACountingUnlockAddsNoTimeWhenTheBudgetIsUsedUp(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.pollAs(token, &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 120})
	e.askForTime("r1", 60, "")

	page := e.get(reviewPath).Body.String()

	if want := `<p class="warning" data-used-up>Anna has no time left today, so an unlock that counts adds no time.`; !strings.Contains(page, want) {
		t.Errorf("the review lacks %q:\n%s", want, page)
	}
	if !strings.Contains(page, `name="counts" value="1" checked`) {
		t.Error("counting is not checked: it must never be unticked silently")
	}
}

func TestReviewOfARequestThatChangedSaysSoAndShowsTheCurrentState(t *testing.T) {
	for name, tc := range map[string]struct {
		change       func(e *webEnv)
		wantNewAsk   bool
		wantApproval bool
	}{
		"replaced by a newer request": {func(e *webEnv) {
			e.inTx(func(tx *store.Tx) error {
				_, err := tx.OfferRequest(e.anna.ID, store.TimeRequest{ID: "r2", SpanMinutes: 15, Made: e.now, State: store.RequestPending}, e.now)
				return err
			})
		}, true, false},
		"denied by the other parent": {func(e *webEnv) {
			e.post(e.childPath()+"/request/deny", url.Values{"request": {"r1"}})
		}, false, false},
		"approved by the other parent": {func(e *webEnv) {
			e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}, "request": {"r1"}})
		}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWebEnv(t)
			e.logIn()
			e.askForTime("r1", 60, "")
			tc.change(e)
			before := e.dump()

			rec := e.get(reviewPath)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d", reviewPath, rec.Code)
			}
			page := rec.Body.String()
			for _, want := range []string{"This request changed; nothing was approved", "Anna has 120 min left on the shared budget today.", `href="/children/1"`} {
				if !strings.Contains(page, want) {
					t.Errorf("the page lacks %q:\n%s", want, page)
				}
			}
			if tc.wantApproval && !strings.Contains(page, "Unlocked until 13:00, counts toward the limit.") {
				t.Errorf("the page does not show the unlock of the other parent:\n%s", page)
			}
			if got := strings.Contains(page, `href="/children/1?approve=r2"`); got != tc.wantNewAsk {
				t.Errorf("link to the newer request shown = %v, want %v:\n%s", got, tc.wantNewAsk, page)
			}
			if strings.Contains(page, `<button>Approve</button>`) {
				t.Errorf("a request that changed can still be approved:\n%s", page)
			}
			if diff := cmp.Diff(before, e.dump()); diff != "" {
				t.Errorf("store changed by opening the review (-before +after):\n%s", diff)
			}
		})
	}
}

func TestReviewOfAnUnknownChildIsNotFound(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	if rec := e.get("/children/99?approve=r1"); rec.Code != http.StatusNotFound {
		t.Errorf("review of an unknown child = %d, want 404", rec.Code)
	}
}

func TestOverviewAndChildPageLeadToTheReview(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 60, "")

	for _, path := range []string{"/", e.childPath()} {
		page := e.get(path).Body.String()
		if !strings.Contains(page, `href="`+reviewPath+`"`) {
			t.Errorf("GET %s has no link to the review:\n%s", path, page)
		}
		if strings.Contains(page, `>Approve</`) {
			t.Errorf("GET %s offers Approve outside the review:\n%s", path, page)
		}
	}
}
