package server

import (
	"net/url"
	"strings"
	"testing"
	"time"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// dialogOf returns the dialog with the id from the page.
func dialogOf(t *testing.T, page, id string) string {
	t.Helper()
	return between(t, page, `<dialog id="`+id+`"`, "</dialog>")
}

func TestUnlockDialogStartsWithAnHourCountingAndShowsEveryEndTime(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	for _, path := range []string{"/", e.childPath()} {
		dialog := dialogOf(t, e.get(path).Body.String(), "unlock-1")
		for _, want := range []string{
			`action="/children/1/grant"`,
			`name="span" value="15" data-end="12:15">`, `name="span" value="30" data-end="12:30">`,
			`name="span" value="60" data-end="13:00" checked autofocus>`,
			`name="span" value="120" data-end="14:00">`, `name="span" value="180" data-end="15:00">`,
			`name="span" value="day" data-end="Wed 00:00">`,
			`name="counts" value="1" checked`,
			"Counts: lifts the time windows, but the time still comes off the budget. Doesn't count: lifts the windows and the budget, and the time isn't counted.",
			`Ends about <strong data-end-text>13:00</strong>.`,
		} {
			if !strings.Contains(dialog, want) {
				t.Errorf("GET %s: the unlock dialog lacks %q:\n%s", path, want, dialog)
			}
		}
		if strings.Contains(dialog, "Replaces") || strings.Contains(dialog, "data-used-up") {
			t.Errorf("GET %s: the unlock dialog replaces nothing and the budget is not used up:\n%s", path, dialog)
		}
	}
}

func TestUnlockDialogSaysWhichUnlockItReplaces(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}})

	dialog := dialogOf(t, e.get("/").Body.String(), "unlock-1")

	if want := "Replaces the current unlock (until 13:00)."; !strings.Contains(dialog, want) {
		t.Errorf("the unlock dialog lacks %q:\n%s", want, dialog)
	}
}

func TestTheEndOfTheRestOfTheDayIsTheNextReset(t *testing.T) {
	for name, tc := range map[string]struct {
		now       time.Time
		wantShown string
		wantFlash string
	}{
		"before midnight, budget day starts at 04:00": {time.Date(2026, 12, 29, 23, 30, 0, 0, time.UTC), "Wed 04:00", "Unlocked Anna until Wed 04:00"},
		"after midnight, still the old budget day":    {time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC), "04:00", "Unlocked Anna until 04:00"},
		"after the reset, the next one":               {time.Date(2026, 12, 30, 5, 0, 0, 0, time.UTC), "Thu 04:00", "Unlocked Anna until Thu 04:00"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWebEnv(t)
			e.logIn()
			e.anna.Rules.ResetMinute = 4 * 60
			e.inTx(func(tx *store.Tx) error { return tx.UpdateChild(e.anna) })
			e.now = tc.now

			dialog := dialogOf(t, e.get("/").Body.String(), "unlock-1")

			if want := `name="span" value="day" data-end="` + tc.wantShown + `">`; !strings.Contains(dialog, want) {
				t.Errorf("the unlock dialog lacks %q:\n%s", want, dialog)
			}
			// What the page promises is what the POST then does.
			rec := e.post(e.childPath()+"/grant", url.Values{"span": {"day"}, "counts": {"1"}})
			wantRedirect(t, rec, e.childPath())
			if page := e.get(e.childPath()).Body.String(); !strings.Contains(page, tc.wantFlash) {
				t.Errorf("after unlocking for the rest of the day the page lacks %q:\n%s", tc.wantFlash, page)
			}
		})
	}
}

func TestUnlockDialogSaysACountingUnlockAddsNoTimeOnceAllBudgetsAreUsedUp(t *testing.T) {
	for name, tc := range map[string]struct {
		sharedUsed int
		ownUsed    int // of an own budget of 30 minutes; negative: no such login
		want       bool
	}{
		"time left on the shared budget": {sharedUsed: 40, ownUsed: -1, want: false},
		"shared budget used up":          {sharedUsed: 120, ownUsed: -1, want: true},
		"an own budget still has time":   {sharedUsed: 120, ownUsed: 10, want: false},
		"every budget used up":           {sharedUsed: 120, ownUsed: 30, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWebEnv(t)
			e.logIn()
			_, computerToken := e.addComputer("desktop")
			e.link("Anna", "desktop", 1000, nil)
			reports := []*screentimev1.LoginReport{{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: uint32(tc.sharedUsed)}}
			if tc.ownUsed >= 0 {
				e.link("Anna", "desktop", 1001, []int{30, 30, 30, 30, 30, 30, 30})
				reports = append(reports, &screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", UsedMinutes: uint32(tc.ownUsed)})
			}
			e.pollAs(computerToken, reports...)

			for _, path := range []string{"/", e.childPath()} {
				dialog := dialogOf(t, e.get(path).Body.String(), "unlock-1")
				hint := `Anna has no time left today, so an unlock that counts adds no time. Untick "Counts toward the limit" to let Anna on anyway.`
				if got := strings.Contains(dialog, hint); got != tc.want {
					t.Errorf("GET %s: hint shown = %v, want %v:\n%s", path, got, tc.want, dialog)
				}
				if !strings.Contains(dialog, `name="counts" value="1" checked`) {
					t.Errorf("GET %s: counting is not preselected", path)
				}
			}
		})
	}
}

func TestAddMinutesDialogHasThePresetsAndANumberField(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	for _, path := range []string{"/", e.childPath()} {
		dialog := dialogOf(t, e.get(path).Body.String(), "minutes-1")
		for _, want := range []string{
			`action="/children/1/extra-minutes"`, "Add minutes for Anna",
			`data-minutes="15"`, `data-minutes="30"`, `data-minutes="60"`,
			`<input id="minutes-field-1" type="number" name="minutes" min="1" max="1440" value="15"`,
		} {
			if !strings.Contains(dialog, want) {
				t.Errorf("GET %s: the add minutes dialog lacks %q:\n%s", path, want, dialog)
			}
		}
	}
}
