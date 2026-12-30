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

// useOf is the days with used minutes and the days with hourly use of Anna's one login.
type useOf struct {
	UsageDays, HourDays []string
	GrantsUntil         []time.Time
}

// fillAnnasHistory gives Anna a login with use and hours on three budget days (the third is the
// current one on Tuesday 2026-12-29), a grant that ended long ago and one that is running.
func (e *webEnv) fillAnnasHistory() store.Login {
	e.t.Helper()
	var login store.Login
	e.inTx(func(tx *store.Tx) error {
		if _, _, err := tx.AddComputer("desk"); err != nil {
			return err
		}
		var err error
		if login, err = tx.LinkLogin("Anna", "desk", 1000, nil); err != nil {
			return err
		}
		for _, day := range statisticsDays {
			if err := tx.RecordReport(login.ID, day, 5, 0, false, e.now); err != nil {
				return err
			}
			if err := tx.RecordHours(login.ID, day, map[int]int{9: 5}); err != nil {
				return err
			}
		}
		if err := tx.SetGrant(e.anna.ID, rules.Grant{Until: e.now.AddDate(0, -1, 0)}, e.now.AddDate(0, -1, 0).Add(-time.Hour), ""); err != nil {
			return err
		}
		return tx.SetGrant(e.anna.ID, rules.Grant{Until: e.now.Add(time.Hour)}, e.now, "")
	})
	return login
}

// statisticsDays are an old budget day, the previous one and the current one.
var statisticsDays = []string{"2026-12-20", "2026-12-28", "2026-12-29"}

func (e *webEnv) annasUse(login store.Login) useOf {
	e.t.Helper()
	var use useOf
	e.inTx(func(tx *store.Tx) error {
		for _, day := range statisticsDays {
			if minutes, err := tx.UsedMinutes(login, day); err != nil {
				return err
			} else if minutes > 0 {
				use.UsageDays = append(use.UsageDays, day)
			}
			if hours, err := tx.HourMinutes(login.ID, day); err != nil {
				return err
			} else if len(hours) > 0 {
				use.HourDays = append(use.HourDays, day)
			}
		}
		history, err := tx.GrantHistory(e.anna.ID)
		for _, record := range history {
			use.GrantsUntil = append(use.GrantsUntil, record.Until)
		}
		return err
	})
	return use
}

func TestTurningStatisticsOffKeepsOnlyWhatTheLimitsNeed(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	login := e.fillAnnasHistory()
	want := e.dump()
	want.Children[0].Statistics = false
	want.GrantHistory["Anna"] = want.GrantHistory["Anna"][1:] // the old grant goes

	wantRedirect(t, e.post(e.childPath()+"/statistics", url.Values{"statistics": {"off"}}), e.childPath()+"?saved")

	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after turning statistics off (-want +got):\n%s", diff)
	}
	wantUse := useOf{UsageDays: statisticsDays[1:], GrantsUntil: []time.Time{e.now.Add(time.Hour)}}
	if diff := cmp.Diff(wantUse, e.annasUse(login)); diff != "" {
		t.Errorf("Anna's use after turning statistics off (-want +got):\n%s", diff)
	}
}

func TestTurningStatisticsOnAgainRestoresNothing(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	login := e.fillAnnasHistory()
	e.post(e.childPath()+"/statistics", url.Values{"statistics": {"off"}})
	want := e.dump()
	want.Children[0].Statistics = true

	wantRedirect(t, e.post(e.childPath()+"/statistics", url.Values{"statistics": {"on"}}), e.childPath()+"?saved")

	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after turning statistics on (-want +got):\n%s", diff)
	}
	if got := e.annasUse(login).UsageDays; len(got) != 2 {
		t.Errorf("usage days after turning statistics on = %v, want the 2 that were kept", got)
	}
}

func TestStatisticsRefusesAnythingButOnOrOff(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	login := e.fillAnnasHistory()
	before, use := e.dump(), e.annasUse(login)

	rec := e.post(e.childPath()+"/statistics", url.Values{"statistics": {"maybe"}})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("statistics=maybe = %d, want 400", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
	if diff := cmp.Diff(use, e.annasUse(login)); diff != "" {
		t.Errorf("history changed (-before +after):\n%s", diff)
	}
}

func TestStatisticsNeedTheCSRFToken(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()

	rec := e.serve(request{method: http.MethodPost, path: e.childPath() + "/statistics", form: url.Values{"statistics": {"off"}}})

	if rec.Code != http.StatusForbidden {
		t.Errorf("turning off without a token = %d, want 403", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestChildPageOffersTheOppositeOfTheCurrentSetting(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	page := e.get(e.childPath()).Body.String()
	for _, want := range []string{`action="/children/1/statistics"`, `onsubmit="return confirm(`, `name="statistics" value="off"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the child page with statistics on lacks %q:\n%s", want, page)
		}
	}

	e.post(e.childPath()+"/statistics", url.Values{"statistics": {"off"}})
	page = e.get(e.childPath()).Body.String()
	if !strings.Contains(page, `name="statistics" value="on"`) || strings.Contains(page, `value="off"`) {
		t.Errorf("the child page with statistics off offers the wrong button:\n%s", page)
	}
}
