package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

func TestGrantStoresItsEndAndKind(t *testing.T) {
	noon := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		form      url.Values
		resetHour int
		now       time.Time
		want      rules.Grant
	}{
		"15 min, counting":        {url.Values{"span": {"15"}, "counts": {"1"}}, 0, noon, rules.Grant{Until: noon.Add(15 * time.Minute), Counts: true}},
		"30 min, not counting":    {url.Values{"span": {"30"}}, 0, noon, rules.Grant{Until: noon.Add(30 * time.Minute)}},
		"1 hour":                  {url.Values{"span": {"60"}, "counts": {"1"}}, 0, noon, rules.Grant{Until: noon.Add(time.Hour), Counts: true}},
		"2 hours":                 {url.Values{"span": {"120"}}, 0, noon, rules.Grant{Until: noon.Add(2 * time.Hour)}},
		"3 hours":                 {url.Values{"span": {"180"}, "counts": {"1"}}, 0, noon, rules.Grant{Until: noon.Add(3 * time.Hour), Counts: true}},
		"rest of the day":         {url.Values{"span": {"day"}}, 0, noon, rules.Grant{Until: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)}},
		"rest of the day, resets": {url.Values{"span": {"day"}}, 4, noon, rules.Grant{Until: time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)}},
		// 02:00 still belongs to Monday's budget day, which ends at 04:00 today.
		"rest of the day before the reset": {url.Values{"span": {"day"}}, 4, time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC), rules.Grant{Until: time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC)}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWebEnv(t)
			e.logIn()
			e.anna.Rules.ResetMinute = test.resetHour * 60
			e.inTx(func(tx *store.Tx) error { return tx.UpdateChild(e.anna) })
			e.now = test.now
			before := e.dump()

			wantRedirect(t, e.post(e.childPath()+"/grant", test.form), e.childPath())

			want := before
			want.Grants = map[string]rules.Grant{"Anna": test.want}
			want.GrantHistory = map[string][]store.GrantRecord{"Anna": {{From: test.now, Until: test.want.Until, Counts: test.want.Counts}}}
			if diff := cmp.Diff(want, e.dump()); diff != "" {
				t.Errorf("store after the grant (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGrantReplacesTheOldOneAndCanBeEnded(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()

	first := e.now
	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}})
	e.now = e.now.Add(10 * time.Minute)
	second := e.now
	wantRedirect(t, e.post(e.childPath()+"/grant", url.Values{"span": {"15"}, "counts": {"1"}}), e.childPath())
	want := before
	want.Grants = map[string]rules.Grant{"Anna": {Until: second.Add(15 * time.Minute), Counts: true}}
	want.GrantHistory = map[string][]store.GrantRecord{"Anna": {
		{From: first, Until: first.Add(time.Hour), Ended: second},
		{From: second, Until: second.Add(15 * time.Minute), Counts: true},
	}}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after the second grant (-want +got):\n%s", diff)
	}

	e.now = e.now.Add(5 * time.Minute)
	ended := e.now
	wantRedirect(t, e.post(e.childPath()+"/grant/end", url.Values{}), e.childPath())
	want.Grants = map[string]rules.Grant{}
	want.GrantHistory["Anna"][1].Ended = ended
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after ending it (-want +got):\n%s", diff)
	}
}

func TestGrantRefusesAnUnknownSpan(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()
	for _, span := range []string{"", "0", "45", "forever"} {
		rec := e.post(e.childPath()+"/grant", url.Values{"span": {span}})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Unlock: choose") {
			t.Errorf("span %q = %d, want 400 with the message", span, rec.Code)
		}
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestPagesOfferGrantsAndShowTheActiveOne(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	offered := []string{
		`action="/children/1/grant"`, `name="span" value="15"`, `name="span" value="30"`, `name="span" value="60"`,
		`name="span" value="120"`, `name="span" value="180"`,
		`name="span" value="day"`, `name="counts" value="1" checked`,
	}
	for _, path := range []string{"/", e.childPath()} {
		page := e.get(path).Body.String()
		for _, want := range offered {
			if !strings.Contains(page, want) {
				t.Errorf("GET %s lacks %q:\n%s", path, want, page)
			}
		}
		if strings.Contains(page, "Unlocked until") || strings.Contains(page, "/grant/end") {
			t.Errorf("GET %s shows a grant before there is one:\n%s", path, page)
		}
	}

	e.post(e.childPath()+"/grant", url.Values{"span": {"30"}})
	for path, line := range map[string]string{"/": "Unlocked until Tue 12:30 · doesn't count toward the limit", e.childPath(): "Unlocked until Tue 12:30, doesn't count toward the limit."} {
		page := e.get(path).Body.String()
		for _, want := range []string{line, `action="/children/1/grant/end"`} {
			if !strings.Contains(page, want) {
				t.Errorf("GET %s lacks %q:\n%s", path, want, page)
			}
		}
	}

	e.post(e.childPath()+"/grant", url.Values{"span": {"15"}, "counts": {"1"}})
	if page := e.get("/").Body.String(); !strings.Contains(page, "Unlocked until Tue 12:15 · counts toward the limit") {
		t.Errorf("overview lacks the counting grant:\n%s", page)
	}

	e.now = e.now.Add(15 * time.Minute)
	if page := e.get("/").Body.String(); strings.Contains(page, "Unlocked until") {
		t.Errorf("overview shows a grant that has ended:\n%s", page)
	}
}

func TestPollCarriesTheActiveGrantToEveryLoginOfTheChild(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "desktop", 1001, []int{60, 60, 60, 60, 60, 60, 60})
	e.inTx(func(tx *store.Tx) error { _, err := tx.AddChild("Ben"); return err })
	e.link("Ben", "desktop", 1002, nil)

	grantUntilOf := func(uid uint32) (until time.Time, counts bool) {
		state := e.pollAs(token).Logins[uid]
		if state.GrantUntil != nil {
			until = state.GrantUntil.AsTime()
		}
		return until, state.GrantCounts
	}
	if until, counts := grantUntilOf(1000); !until.IsZero() || counts {
		t.Errorf("before a grant, poll says %v, %v", until, counts)
	}

	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}})
	want := e.now.Add(time.Hour)
	for uid, wantUntil := range map[uint32]time.Time{1000: want, 1001: want, 1002: {}} {
		if until, counts := grantUntilOf(uid); !until.Equal(wantUntil) || counts != !wantUntil.IsZero() {
			t.Errorf("uid %d: poll says %v, %v; want %v, %v", uid, until, counts, wantUntil, !wantUntil.IsZero())
		}
	}

	e.now = want
	if until, _ := grantUntilOf(1000); !until.IsZero() {
		t.Errorf("poll sends a grant that has ended: %v", until)
	}
}

func TestPollLeavesTheMinutesLeftAloneDuringANonCountingGrant(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}})

	got := e.pollAs(token, &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 100}).Logins[1000]
	if got.MinutesLeft != 20 {
		t.Errorf("minutes left = %d, want the real 20", got.MinutesLeft)
	}
}
