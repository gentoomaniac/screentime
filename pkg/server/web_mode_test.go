package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// pollWith sends a whole poll as the computer's client.
func (e *webEnv) pollWith(token string, poll *screentimev1.PollRequest) {
	e.t.Helper()
	service := &ClientService{Store: e.store, Location: time.UTC, Now: func() time.Time { return e.now }, Pusher: e.pusher}
	request := connect.NewRequest(poll)
	request.Header().Set("Authorization", "Bearer "+token)
	if _, err := service.Poll(context.Background(), request); err != nil {
		e.t.Fatal(err)
	}
}

func (e *webEnv) setMode(computer store.Computer, mode string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.post(e.computerPath(computer)+"/mode", url.Values{"mode": {mode}})
}

func TestComputerPageOffersArmingAndAsksFirst(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")

	page := e.wantPageWith(e.computerPath(computer), "Not checked in yet", "Arm…")
	wantDialog(t, page, "mode-armed", "/computers/1/mode",
		"From its next check-in desktop locks, logs out and refuses logins for real.", `name="mode" value="armed"`)
	if strings.Contains(page, "Back to test mode") {
		t.Error("a computer in test mode offers to go back to test mode")
	}
}

func TestArmingTakesEffectOnlyOnceTheClientConfirmsIt(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	e.pollWith(token, &screentimev1.PollRequest{AppliedMode: protoTest})

	rec := e.setMode(computer, "armed")
	if got, want := e.feedbackAfter(rec), "desktop is armed from its next check-in"; got != want {
		t.Errorf("feedback = %q, want %q", got, want)
	}
	page := e.wantPageWith(e.computerPath(computer), "Arming requested; applies when desktop next checks in.", "never applies it", "Back to test mode…")
	if strings.Contains(page, "<strong>Armed</strong>") {
		t.Error("the page says Armed before the client applies it")
	}
	wantDialog(t, page, "mode-test", "/computers/1/mode",
		"From its next check-in desktop only records what it would do", `name="mode" value="test"`)

	e.pollWith(token, &screentimev1.PollRequest{AppliedMode: protoArmed})
	page = e.wantPageWith(e.computerPath(computer), "<strong>Armed</strong>", "Back to test mode…")
	if strings.Contains(page, "requested") {
		t.Error("the page still says a change is requested after the client applied it")
	}

	rec = e.setMode(computer, "test")
	if got, want := e.feedbackAfter(rec), "desktop goes back to test mode at its next check-in"; got != want {
		t.Errorf("feedback = %q, want %q", got, want)
	}
	e.wantPageWith(e.computerPath(computer), "<strong>Armed</strong>", "Back to test mode requested; applies when desktop next checks in.")
	e.pollWith(token, &screentimev1.PollRequest{AppliedMode: protoTest})
	e.wantPageWith(e.computerPath(computer), "<strong>Test mode</strong>", "Arm…", "nothing is locked, logged out or shown")
}

func TestComputerPageSaysAnOlderClientEnforcesAnyway(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	e.pollWith(token, &screentimev1.PollRequest{}) // no applied mode: a client before test mode

	e.wantPageWith(e.computerPath(computer), "<strong>Armed</strong>", "This client is older than 0.4 and enforces anyway.")
}

func TestComputerPageAsksForArmingOfAComputerThatNeverCheckedIn(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")
	e.setMode(computer, "armed")

	page := e.wantPageWith(e.computerPath(computer), "Arming requested; applies when desktop first checks in.")
	if strings.Contains(page, "<strong>Armed</strong>") {
		t.Error("a computer that never checked in is shown as armed")
	}
}

func TestSetModeRefusesWhatIsNeitherModeAndMissingComputers(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")

	if rec := e.setMode(computer, "enforce"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown mode answered %d, want 400", rec.Code)
	}
	if rec := e.post("/computers/99/mode", url.Values{"mode": {"armed"}}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown computer answered %d, want 404", rec.Code)
	}
	if got := e.dump().Computers[0].Armed; got {
		t.Error("a refused request armed the computer")
	}
}

func TestSetModeNeedsTheCSRFTokenAndALogin(t *testing.T) {
	e := newWebEnv(t)
	computer, _ := e.addComputer("desktop")
	armByStranger := request{method: http.MethodPost, path: e.computerPath(computer) + "/mode", form: url.Values{"mode": {"armed"}}}
	if rec := e.serve(armByStranger); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("not logged in: answered %d to %q, want a redirect to /login", rec.Code, rec.Header().Get("Location"))
	}

	e.logIn()
	if rec := e.serve(armByStranger); rec.Code != http.StatusForbidden {
		t.Errorf("without the CSRF token: answered %d, want 403", rec.Code)
	}
	if e.dump().Computers[0].Armed {
		t.Error("a request without the CSRF token changed the mode")
	}
}

func TestActivityListsWhatTheClientDidNewestFirstByChild(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	event := func(seq uint64, ago time.Duration, uid uint32, kind screentimev1.ActionKind, simulated bool, text string) *screentimev1.ActionEvent {
		return &screentimev1.ActionEvent{Seq: seq, Time: timestamppb.New(e.now.Add(-ago)), Uid: uid, Kind: kind, Simulated: simulated, Text: text}
	}
	e.pollWith(token, &screentimev1.PollRequest{AppliedMode: protoTest, Events: []*screentimev1.ActionEvent{
		event(1, 8*24*time.Hour, 1000, screentimev1.ActionKind_ACTION_KIND_LOCK, true, "too old"),
		event(2, 3*time.Hour, 1000, screentimev1.ActionKind_ACTION_KIND_LOCK, true, "time used up"),
		event(3, 2*time.Hour, 1000, screentimev1.ActionKind_ACTION_KIND_LOCK, false, "time used up"),
		event(4, time.Hour, 1000, screentimev1.ActionKind_ACTION_KIND_LOGOUT, true, "grace period over, time used up"),
		event(5, 50*time.Minute, 1000, screentimev1.ActionKind_ACTION_KIND_NOTIFY, true, "10 minutes of screen time left"),
		event(6, 40*time.Minute, 1000, screentimev1.ActionKind_ACTION_KIND_TERMINAL_MESSAGE, true, "bye"),
		event(7, 30*time.Minute, 1000, screentimev1.ActionKind_ACTION_KIND_LOGIN_DENIED, true, "outside the allowed hours"),
		event(8, 20*time.Minute, 1005, screentimev1.ActionKind_ACTION_KIND_LOCK, true, "<script>alert(1)</script>"),
		event(9, 10*time.Minute, 0, screentimev1.ActionKind_ACTION_KIND_EVENTS_DROPPED, false, "100"),
	}})

	page := e.wantPageWith(e.computerPath(computer),
		"Would lock Anna&#39;s session · time used up",
		"Locked Anna&#39;s session · time used up",
		"Would log Anna out · grace period over, time used up",
		"Would show Anna a notice · 10 minutes of screen time left",
		"Would write to Anna&#39;s terminal · bye",
		"Would refuse Anna&#39;s login · outside the allowed hours",
		"Would lock uid 1005&#39;s session",
		"100 events were lost",
		"Tue 29 Dec 11:50", // the server's time zone, UTC here
	)
	if strings.Contains(page, "too old") {
		t.Error("an event from before the last 7 days is listed")
	}
	if strings.Contains(page, "<script>alert") {
		t.Error("the text of an event is not escaped")
	}
	if first, last := strings.Index(page, "100 events were lost"), strings.Index(page, "Would lock Anna&#39;s session"); first > last {
		t.Error("the activity is not newest first")
	}
}

func TestActivityShowsAtMostTheNewestTwoHundred(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	var events []*screentimev1.ActionEvent
	for seq := 1; seq <= maxActivityShown+1; seq++ {
		events = append(events, &screentimev1.ActionEvent{
			Seq: uint64(seq), Time: timestamppb.New(e.now.Add(-time.Duration(maxActivityShown+2-seq) * time.Minute)), Uid: 1000,
			Kind: screentimev1.ActionKind_ACTION_KIND_NOTIFY, Text: fmt.Sprintf("number %d.", seq),
		})
	}
	e.pollWith(token, &screentimev1.PollRequest{AppliedMode: protoTest, Events: events})

	page := e.get(e.computerPath(computer)).Body.String()

	if strings.Contains(page, "number 1.") || !strings.Contains(page, fmt.Sprintf("number %d.", maxActivityShown+1)) {
		t.Errorf("the list does not show the newest %d and no more", maxActivityShown)
	}
}

func TestActivityIsEmptyWithAHint(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")

	e.wantPageWith(e.computerPath(computer), "Nothing yet.")
}

func TestOverviewAndProfileSayWhichComputersAreInTestMode(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, desktopToken := e.addComputer("desktop")
	_, laptopToken := e.addComputer("laptop")
	e.addComputer("shed") // nobody's computer: no line
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "laptop", 1001, nil)
	e.pollWith(desktopToken, &screentimev1.PollRequest{AppliedMode: protoTest})
	e.pollWith(laptopToken, &screentimev1.PollRequest{AppliedMode: protoArmed})

	for _, path := range []string{"/", e.childPath()} {
		page := e.wantPageWith(path, "desktop is in test mode: nothing is locked")
		if strings.Contains(page, "laptop is in test mode") || strings.Contains(page, "shed is in test mode") {
			t.Errorf("%s names a computer that is armed or not Anna's:\n%s", path, page)
		}
	}
}

func TestOverviewHasNoTestModeLineOnceAllComputersAreArmed(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.pollWith(token, &screentimev1.PollRequest{AppliedMode: protoArmed})

	if page := e.get("/").Body.String(); strings.Contains(page, "test mode") {
		t.Errorf("the overview talks about test mode:\n%s", page)
	}
}

func TestOverviewSaysAComputerThatNeverCheckedInIsInTestMode(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)

	e.wantPageWith("/", "desktop is in test mode: nothing is locked")

	// Asked to arm, but with no client yet to do it, it is no longer called a test: nothing says
	// what it does.
	e.setMode(computer, "armed")
	if page := e.get("/").Body.String(); strings.Contains(page, "desktop is in test mode") {
		t.Errorf("a computer asked to arm that never checked in is called in test mode:\n%s", page)
	}
}
