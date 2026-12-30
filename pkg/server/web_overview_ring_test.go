package server

import (
	"net/url"
	"strings"
	"testing"
	"time"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

func TestRingStateFollowsTheMinutesLeftAndTheFirstWarning(t *testing.T) {
	for _, test := range []struct {
		name    string
		allowed bool
		left    int
		warning []int
		want    string
	}{
		{"plenty left", true, 11, []int{2, 10}, ringOK},
		{"at the first warning minute", true, 10, []int{2, 10}, ringWarning},
		{"below it", true, 3, []int{10, 2}, ringWarning},
		{"out of time", false, 0, []int{10, 2}, ringOut},
		{"blocked by the schedule with time left", false, 50, []int{10, 2}, ringOut},
		{"no warnings set, minutes left", true, 1, nil, ringOK},
		{"no warnings set, unlocked with nothing left", true, 0, nil, ringWarning},
	} {
		if got := ringStateOf(test.allowed, test.left, test.warning); got != test.want {
			t.Errorf("%s: state = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestRingFillIsTheShareOfTheBudgetLeft(t *testing.T) {
	// The circumference of the ring is 2 * pi * 42, about 263.9.
	for _, test := range []struct {
		left, budget int
		want         string
	}{{0, 120, "0.0"}, {60, 120, "131.9"}, {120, 120, "263.9"}, {150, 120, "263.9"}, {-5, 120, "0.0"}, {10, 0, "0.0"}} {
		if got := ringFill(test.left, test.budget); got != test.want {
			t.Errorf("ringFill(%d, %d) = %s, want %s", test.left, test.budget, got, test.want)
		}
	}
}

func (e *webEnv) threeChildrenInThreeStates() {
	e.t.Helper()
	e.inTx(func(tx *store.Tx) error {
		if _, err := tx.AddChild("Ben"); err != nil {
			return err
		}
		_, err := tx.AddChild("Cleo")
		return err
	})
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Ben", "desktop", 1001, nil)
	e.link("Cleo", "desktop", 1002, nil)
	e.pollAs(token,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 40},
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", UsedMinutes: 112},
		&screentimev1.LoginReport{Uid: 1002, BudgetDay: "2026-12-29", UsedMinutes: 120})
}

func TestOverviewRingColourAndTextFollowTheState(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.threeChildrenInThreeStates()

	page := e.get("/").Body.String()

	cards := strings.Split(page, `<article class="child-card"`)[1:]
	if len(cards) != 3 {
		t.Fatalf("%d child cards, want 3", len(cards))
	}
	for i, want := range []struct{ ring, text string }{
		{`class="ring ring-ok"`, ""},
		{`class="ring ring-warning"`, "Almost out of time"},
		{`class="ring ring-out"`, "No time left"},
	} {
		if !strings.Contains(cards[i], want.ring) {
			t.Errorf("card %d lacks %s:\n%s", i, want.ring, cards[i])
		}
		if want.text == "" && strings.Contains(cards[i], `class="state `) {
			t.Errorf("card %d says something about the state although all is well", i)
		}
		if want.text != "" && !strings.Contains(cards[i], want.text) {
			t.Errorf("card %d lacks %q", i, want.text)
		}
	}
}

func TestOverviewBlockedByScheduleSaysSoInsteadOfNoTimeLeft(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.anna.Rules.Denied[time.Tuesday] = []rules.Window{{Start: 0, End: minutesPerDay}}
	e.inTx(func(tx *store.Tx) error { return tx.UpdateChild(e.anna) })

	page := e.get("/").Body.String()

	if !strings.Contains(page, "Not allowed right now") || strings.Contains(page, "No time left") {
		t.Errorf("a blocked child with minutes left:\n%s", page)
	}
	if !strings.Contains(page, `class="ring ring-out"`) {
		t.Error("the ring of a blocked child is not red")
	}
	if !strings.Contains(page, `icons.svg#blocked-clock`) {
		t.Error("a child blocked by the schedule has no blocked-clock icon")
	}
}

func TestOverviewListsRequestsFirstAndKeepsTheChildrenInOrder(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.threeChildrenInThreeStates()
	before := e.get("/").Body.String()

	e.inTx(func(tx *store.Tx) error {
		_, err := tx.OfferRequest(3, store.TimeRequest{ID: "r1", SpanMinutes: 30, Made: e.now, State: store.RequestPending}, e.now)
		return err
	})
	after := e.get("/").Body.String()

	if strings.Contains(before, "Asking for more time") {
		t.Error("the requests block shows without a request")
	}
	if requests, firstCard := strings.Index(after, "Asking for more time"), strings.Index(after, `<article class="child-card"`); requests < 0 || requests > firstCard {
		t.Errorf("the requests block is at %d, the first child at %d", requests, firstCard)
	}
	names := func(page string) string {
		var found []string
		for _, part := range strings.Split(page, `<h2 id="child-`)[1:] {
			_, after, _ := strings.Cut(part, `">`)
			_, rest, _ := strings.Cut(after, `">`)
			found = append(found, strings.SplitN(rest, "<", 2)[0])
		}
		return strings.Join(found, ",")
	}
	if names(before) != "Anna,Ben,Cleo" || names(after) != names(before) {
		t.Errorf("order before %q, after a request %q", names(before), names(after))
	}
}

func TestOverviewKeepsEveryActionReachable(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 60, "")
	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}})

	page := e.get("/").Body.String()

	for _, want := range []string{
		`href="/children/1#minutes"`, // Add minutes
		`<summary class="button quiet">Unlock…</summary>`,
		`name="span" value="15"`, `name="span" value="day"`, // the unlock presets
		`action="/children/1/grant/end"`,
		`href="/children/1?approve=r1"`, `action="/children/1/request/deny"`,
		`action="/children"`, // add a child
	} {
		if !strings.Contains(page, want) {
			t.Errorf("overview lacks %q", want)
		}
	}
}

func TestOverviewSaysHowLongAgoAComputerReported(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("laptop")
	e.link("Anna", "laptop", 1000, nil)
	e.pollAs(token, &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29"})

	e.now = e.now.Add(40 * time.Second)
	if page := e.get("/").Body.String(); !strings.Contains(page, "laptop · reported 40 s ago") {
		t.Errorf("overview lacks the report after 40 s:\n%s", page)
	}
	e.now = e.now.Add(50 * time.Second)
	if page := e.get("/").Body.String(); !strings.Contains(page, "laptop · reported 1 min ago") {
		t.Errorf("overview lacks the report after 90 s:\n%s", page)
	}
}
