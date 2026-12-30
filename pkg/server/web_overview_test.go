package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// pollAs reports to the server as the computer, the way a client does.
func (e *webEnv) pollAs(token string, reports ...*screentimev1.LoginReport) *screentimev1.PollResponse {
	e.t.Helper()
	response, err := e.pollAsError(token, reports...)
	if err != nil {
		e.t.Fatal(err)
	}
	return response
}

func (e *webEnv) pollAsError(token string, reports ...*screentimev1.LoginReport) (*screentimev1.PollResponse, error) {
	e.t.Helper()
	service := &ClientService{Store: e.store, Location: time.UTC, Now: func() time.Time { return e.now }, Pusher: e.pusher}
	request := connect.NewRequest(&screentimev1.PollRequest{Logins: reports})
	request.Header().Set("Authorization", "Bearer "+token)
	response, err := service.Poll(context.Background(), request)
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (e *webEnv) addComputer(name string) (store.Computer, string) {
	e.t.Helper()
	var computer store.Computer
	var token string
	e.inTx(func(tx *store.Tx) error {
		var err error
		computer, token, err = tx.AddComputer(name)
		return err
	})
	return computer, token
}

func (e *webEnv) link(child, computer string, uid uint32, ownBudget []int) store.Login {
	e.t.Helper()
	var login store.Login
	e.inTx(func(tx *store.Tx) error {
		var err error
		login, err = tx.LinkLogin(child, computer, uid, ownBudget)
		return err
	})
	return login
}

func TestOverviewShowsWhatPollAnswers(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, desktopToken := e.addComputer("desktop")
	_, laptopToken := e.addComputer("laptop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "laptop", 1001, []int{60, 60, 60, 60, 60, 60, 60})
	e.link("Anna", "laptop", 1002, nil)
	e.inTx(func(tx *store.Tx) error { return tx.AddExtraMinutes(e.anna.ID, "2026-12-29", 15) })

	e.pollAs(desktopToken, &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 40})
	laptop := e.pollAs(laptopToken,
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", UsedMinutes: 25},
		&screentimev1.LoginReport{Uid: 1002, BudgetDay: "2026-12-29", UsedMinutes: 30})

	sharedLeft := laptop.Logins[1002].MinutesLeft // what Poll tells the client for the shared budget
	ownLeft := laptop.Logins[1001].MinutesLeft
	if sharedLeft != 65 || ownLeft != 35 {
		t.Errorf("Poll says %d and %d minutes left, want 65 and 35", sharedLeft, ownLeft)
	}
	page := e.get("/").Body.String()
	for _, want := range []string{
		fmt.Sprintf(`<text class="left" x="50" y="55">%d</text>`, sharedLeft),
		"70 of 135 min used today",
		fmt.Sprintf("laptop (uid 1001) has its own budget: %d min left (25 of 60 used)", ownLeft),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("overview lacks %q:\n%s", want, page)
		}
	}
}

func TestOverviewShowsWhichLoginsAreOnAndWhichCanGetAroundTheLimits(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "desktop", 1001, nil)
	e.pollAs(token,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29"},
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", IsAdmin: true})

	e.now = e.now.Add(loginIsOnWithin)
	page := e.get("/").Body.String()
	if got := strings.Count(page, "desktop · reported 2 min ago"); got != 1 {
		t.Errorf("%d reporting lines for the desktop at the 2 minute mark, want 1:\n%s", got, page)
	}
	if got := strings.Count(page, "can get around the limits"); got != 1 {
		t.Errorf("%d admin warnings, want 1 (uid 1001):\n%s", got, page)
	}

	e.now = e.now.Add(time.Second)
	page = e.get("/").Body.String()
	if strings.Contains(page, "reported") || !strings.Contains(page, "Last seen Tue 12:00 on desktop") {
		t.Errorf("after 2 minutes and a second, want no computer reporting and the last seen time:\n%s", page)
	}
}

func TestOverviewShowsAChildWithoutLogins(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	page := e.get("/").Body.String()
	for _, want := range []string{"Anna", `<text class="left" x="50" y="55">120</text>`, "0 of 120 min used today", "No computers linked yet"} {
		if !strings.Contains(page, want) {
			t.Errorf("overview lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "after time was up") {
		t.Errorf("overview mentions use after time was up without any:\n%s", page)
	}
}

func TestOverviewShowsTodaysUseAfterTheTimeWasUpOfAllLogins(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "desktop", 1001, []int{60, 60, 60, 60, 60, 60, 60})
	e.pollAs(token,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-28", UsedMinutes: 90, OvertimeMinutes: 30},
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 90, OvertimeMinutes: 5},
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", UsedMinutes: 90, OvertimeMinutes: 7})

	page := e.get("/").Body.String()

	if want := `<p class="warning">Used 12 min after time was up</p>`; !strings.Contains(page, want) {
		t.Errorf("overview lacks %q:\n%s", want, page)
	}
}

func TestOverviewShowsNoUseAfterTheTimeWasUpFromYesterday(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.pollAs(token, &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-28", UsedMinutes: 90, OvertimeMinutes: 30})

	page := e.get("/").Body.String()

	if strings.Contains(page, "after time was up") {
		t.Errorf("overview shows yesterday's use after time was up:\n%s", page)
	}
}
