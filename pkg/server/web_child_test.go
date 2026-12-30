package server

import (
	"fmt"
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

// annasForm is the edit form as the page sends it for Anna as she is now, with the version of her
// stored rules.
func (e *webEnv) annasForm() url.Values {
	form := url.Values{"reset": {"00:00"}, "warning": {"10, 2"}, "grace": {"10"}}
	e.inTx(func(tx *store.Tx) error {
		anna, err := tx.ChildByID(e.anna.ID)
		form.Set("version", formOfChild(anna).Version)
		return err
	})
	for day := range 7 {
		form.Set(fmt.Sprintf("budget-%d", day), "120")
		form.Set(fmt.Sprintf("allowed-mode-%d", day), "all")
	}
	return form
}

// setWindows posts the windows of one day the way the editor does: a list of starts and a list of
// ends, "allowed" or "denied", the rows given as "09:00-11:00".
func setWindows(form url.Values, kind string, day int, rows ...string) {
	starts, ends := []string{}, []string{}
	for _, row := range rows {
		start, end, _ := strings.Cut(row, "-")
		starts, ends = append(starts, start), append(ends, end)
	}
	form[fmt.Sprintf("%s-start-%d", kind, day)] = starts
	form[fmt.Sprintf("%s-end-%d", kind, day)] = ends
}

func (e *webEnv) childPath() string { return fmt.Sprintf("/children/%d", e.anna.ID) }

func (e *webEnv) rulesPath() string { return e.childPath() + "/rules" }

func (e *webEnv) statisticsPath() string { return e.childPath() + "/statistics" }

func TestEditChildStoresTheRules(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()

	form := e.annasForm()
	form.Set("reset", "04:30")
	form.Set("warning", "15, 5,1")
	form.Set("grace", "3")
	form.Set("logout", "1")
	form.Set("budget-1", "90")  // Monday
	form.Set("budget-0", "180") // Sunday
	form.Set("allowed-mode-1", "selected")
	setWindows(form, "allowed", 1, "09:00-11:00", "15:00-17:00")
	form.Set("allowed-mode-3", "selected")
	setWindows(form, "allowed", 3, "16:00-24:00") // Wednesday until the end of the day
	setWindows(form, "denied", 6, "00:00-07:30", "-")
	wantRedirect(t, e.post(e.childPath(), form), e.rulesPath())

	want := before
	want.Children = []store.Child{e.anna}
	rulesWant := &want.Children[0]
	rulesWant.Rules = rules.RuleSet{
		ResetMinute:   4*60 + 30,
		BudgetMinutes: []int{180, 90, 120, 120, 120, 120, 120},
		Allowed:       [][]rules.Window{nil, {{Start: 540, End: 660}, {Start: 900, End: 1020}}, nil, {{Start: 960, End: 1440}}, nil, nil, nil},
		Denied:        [][]rules.Window{nil, nil, nil, nil, nil, nil, {{Start: 0, End: 450}}},
	}
	rulesWant.WarningMinutes = []int{15, 5, 1}
	rulesWant.GraceMinutes = 3
	rulesWant.LogoutAfterGrace = true
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after the edit (-want +got):\n%s", diff)
	}
}

func TestEditChildShowsWhatIsStored(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := e.annasForm()
	form.Set("allowed-mode-3", "selected") // Wednesday
	setWindows(form, "allowed", 3, "09:00-11:00", "16:00-24:00")
	setWindows(form, "denied", 5, "12:00-12:30")
	form.Set("reset", "04:00")
	e.post(e.childPath(), form)

	page := e.get(e.rulesPath()).Body.String()
	for _, want := range []string{
		`name="allowed-mode-3" value="selected" checked`, `name="allowed-mode-2" value="all" checked`,
		`name="allowed-start-3" value="09:00"`, `name="allowed-end-3" value="11:00"`,
		`name="allowed-start-3" value="16:00"`, `name="allowed-end-3" value="24:00"`,
		`name="denied-start-5" value="12:00"`, `name="denied-end-5" value="12:30"`,
		`Budget day starts <strong data-reset-text>04:00</strong>`, `the server's time zone, UTC`,
		`name="reset" value="04:00"`, `name="budget-1" min="0" max="1440" value="120"`,
		`name="warning" value="10, 2"`, `name="grace" min="0" max="1440" value="10"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("child page lacks %q:\n%s", want, page)
		}
	}
}

func TestEditChildLogoutCheckboxIsShownAndTurnedOff(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	if page := e.get(e.rulesPath()).Body.String(); strings.Contains(page, `name="logout" value="1" checked`) {
		t.Errorf("a new child's page has the logout box checked:\n%s", page)
	}

	form := e.annasForm()
	form.Set("logout", "1")
	e.post(e.childPath(), form)
	if page := e.get(e.rulesPath()).Body.String(); !strings.Contains(page, `name="logout" value="1" checked`) {
		t.Errorf("the page does not show the logout box checked:\n%s", page)
	}

	wantRedirect(t, e.post(e.childPath(), e.annasForm()), e.rulesPath()) // box unchecked sends nothing
	want := e.dump()
	want.Children = []store.Child{e.anna}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after unchecking (-want +got):\n%s", diff)
	}
}

func TestEditChildRefusesMistakesAndShowsThemWithWhatWasTyped(t *testing.T) {
	for name, test := range map[string]struct {
		edit        func(form url.Values)
		wantMessage string
	}{
		"bad window": {func(f url.Values) {
			f.Set("allowed-mode-1", "selected")
			setWindows(f, "allowed", 1, "9 to 11-12:00")
		}, `Monday allowed: "9 to 11" is not a time like 09:30`},
		"window without end": {func(f url.Values) { setWindows(f, "denied", 0, "09:00-") }, `Sunday denied: "" is not a time like 09:30`},
		"backwards window":   {func(f url.Values) { setWindows(f, "denied", 0, "11:00-09:00") }, `Sunday denied: 11:00-09:00: the start must be before the end`},
		"window past 24:00":  {func(f url.Values) { setWindows(f, "denied", 0, "23:00-24:01") }, `Sunday denied: "24:01" is after 24:00`},
		"starts at 24:00":    {func(f url.Values) { setWindows(f, "denied", 0, "24:00-24:00") }, `Sunday denied: 24:00-24:00: the start must be before the end`},
		"selected without windows": {func(f url.Values) {
			f.Set("allowed-mode-3", "selected")
			setWindows(f, "allowed", 3, "-") // an unused row
		}, `Wednesday allowed: Selected windows needs at least one window`},
		"selected with no rows at all": {func(f url.Values) { f.Set("allowed-mode-3", "selected") }, `Wednesday allowed: Selected windows needs at least one window`},
		"no mode":                      {func(f url.Values) { f.Del("allowed-mode-3") }, `Wednesday allowed: choose All day or Selected windows`},
		"unknown mode":                 {func(f url.Values) { f.Set("allowed-mode-3", "sometimes") }, `Wednesday allowed: choose All day or Selected windows`},
		"unpaired window": {func(f url.Values) {
			f["denied-start-0"] = []string{"09:00", "10:00"}
			f["denied-end-0"] = []string{"09:30"}
		}, `Sunday denied: "" is not a time like 09:30`},
		"bad reset":         {func(f url.Values) { f.Set("reset", "4am") }, `Reset time: "4am" is not a time like 09:30`},
		"reset at 24:00":    {func(f url.Values) { f.Set("reset", "24:00") }, `Reset time: "24:00" is not before 24:00`},
		"budget too big":    {func(f url.Values) { f.Set("budget-2", "1441") }, `Tuesday budget: "1441" is not a whole number of minutes from 0 to 1440`},
		"negative budget":   {func(f url.Values) { f.Set("budget-2", "-5") }, `Tuesday budget: "-5" is not a whole number`},
		"budget not number": {func(f url.Values) { f.Set("budget-2", "lots") }, `Tuesday budget: "lots" is not a whole number`},
		"bad warning":       {func(f url.Values) { f.Set("warning", "10, soon") }, `Warning minutes: "soon" is not a whole number`},
		"bad grace":         {func(f url.Values) { f.Set("grace", "-1") }, `Grace minutes: "-1" is not a whole number`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWebEnv(t)
			e.logIn()
			before := e.dump()
			form := e.annasForm()
			form.Set("budget-6", "77") // a valid change next to the mistake must not be stored either
			test.edit(form)

			rec := e.post(e.childPath(), form)
			page := rec.Body.String()
			if rec.Code != http.StatusBadRequest || !strings.Contains(page, template2html(test.wantMessage)) {
				t.Errorf("response = %d, want 400 saying %q:\n%s", rec.Code, test.wantMessage, page)
			}
			if !strings.Contains(page, `name="budget-6" min="0" max="1440" value="77"`) {
				t.Errorf("the form does not come back with what was typed:\n%s", page)
			}
			if diff := cmp.Diff(before, e.dump()); diff != "" {
				t.Errorf("store changed (-before +after):\n%s", diff)
			}
		})
	}
}

func TestEditChildKeepsTheWindowsTypedOnAMistake(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := e.annasForm()
	form.Set("allowed-mode-1", "selected")
	setWindows(form, "allowed", 1, "09:00-11:00", "15:00-1700")
	setWindows(form, "denied", 1, "12:00-12:30")
	form.Set("allowed-mode-2", "selected")
	setWindows(form, "allowed", 2, "-")

	page := e.post(e.childPath(), form).Body.String()

	for _, want := range []string{
		`name="allowed-mode-1" value="selected" checked`,
		`name="allowed-start-1" value="09:00"`, `name="allowed-end-1" value="11:00"`,
		`name="allowed-start-1" value="15:00"`, `name="allowed-end-1" value="1700"`,
		`name="denied-start-1" value="12:00"`, `name="denied-end-1" value="12:30"`,
		`name="allowed-mode-2" value="selected" checked`, `name="allowed-mode-0" value="all" checked`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the refused form does not come back with %q:\n%s", want, page)
		}
	}
}

// template2html is text as html/template writes it into a page.
func template2html(text string) string {
	return strings.NewReplacer("&", "&amp;", `"`, "&#34;", "'", "&#39;", "<", "&lt;", ">", "&gt;").Replace(text)
}

func TestAddMinutesAddsToTheCurrentBudgetDay(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.anna.Rules.ResetMinute = 4 * 60
	e.inTx(func(tx *store.Tx) error { return tx.UpdateChild(e.anna) })
	e.now = time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC) // before the reset: still Monday's budget day

	for _, minutes := range []string{"20", "5"} {
		wantRedirect(t, e.post(e.childPath()+"/extra-minutes", url.Values{"minutes": {minutes}}), e.childPath())
	}
	e.inTx(func(tx *store.Tx) error {
		for day, want := range map[string]int{"2026-12-28": 25, "2026-12-29": 0} {
			if got, err := tx.ExtraMinutes(e.anna.ID, day); err != nil || got != want {
				t.Errorf("extra minutes on %s = %d, %v; want %d", day, got, err, want)
			}
		}
		return nil
	})
}

func TestAddMinutesRefusesWhatIsNotAPositiveNumber(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()
	for _, minutes := range []string{"", "0", "-5", "1441", "many"} {
		rec := e.post(e.childPath()+"/extra-minutes", url.Values{"minutes": {minutes}})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Add minutes: want a whole number") {
			t.Errorf("minutes %q = %d, want 400 with the message", minutes, rec.Code)
		}
	}
	e.inTx(func(tx *store.Tx) error {
		if got, err := tx.ExtraMinutes(e.anna.ID, "2026-12-29"); err != nil || got != 0 {
			t.Errorf("extra minutes = %d, %v; want none", got, err)
		}
		return nil
	})
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestLockAndLogOutReachAllLoginsOfTheChildOnly(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.inTx(func(tx *store.Tx) error { _, err := tx.AddChild("Ben"); return err })
	_, desktopToken := e.addComputer("desktop")
	_, laptopToken := e.addComputer("laptop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "laptop", 1001, nil)
	e.link("Ben", "laptop", 1002, nil)

	wantRedirect(t, e.post(e.childPath()+"/command", url.Values{"command": {"lock"}}), e.childPath())
	wantRedirect(t, e.post(e.childPath()+"/command", url.Values{"command": {"logout"}}), e.childPath())

	both := []screentimev1.Command{screentimev1.Command_COMMAND_LOCK_NOW, screentimev1.Command_COMMAND_LOG_OUT_NOW}
	desktop := e.pollAs(desktopToken)
	if diff := cmp.Diff(both, desktop.Logins[1000].PendingCommands); diff != "" {
		t.Errorf("desktop commands (-want +got):\n%s", diff)
	}
	laptop := e.pollAs(laptopToken)
	if diff := cmp.Diff(both, laptop.Logins[1001].PendingCommands); diff != "" {
		t.Errorf("laptop, Anna's login (-want +got):\n%s", diff)
	}
	if got := laptop.Logins[1002].PendingCommands; len(got) != 0 {
		t.Errorf("Ben's login got commands %v", got)
	}
}

func TestUnknownCommandIsRefused(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	if rec := e.post(e.childPath()+"/command", url.Values{"command": {"explode"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown command = %d, want 400", rec.Code)
	}
	if got := e.pollAs(token).Logins[1000].PendingCommands; len(got) != 0 {
		t.Errorf("commands = %v, want none", got)
	}
}

func TestAddChild(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()

	wantRedirect(t, e.post("/children", url.Values{"name": {"  Ben "}}), "/children/2")

	want := before
	want.Children = []store.Child{e.anna, {
		ID:   2,
		Name: "Ben",
		Rules: rules.RuleSet{
			BudgetMinutes: []int{120, 120, 120, 120, 120, 120, 120},
			Allowed:       make([][]rules.Window, 7),
			Denied:        make([][]rules.Window, 7),
		},
		WarningMinutes: []int{10, 2},
		GraceMinutes:   10,
		Statistics:     true,
	}}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after adding Ben (-want +got):\n%s", diff)
	}
}

func TestAddChildRefusesEmptyAndDuplicateNames(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()
	for name, wantMessage := range map[string]string{"": "Give the child a name", "  ": "Give the child a name", "Anna": "There is a child called"} {
		rec := e.post("/children", url.Values{"name": {name}})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantMessage) {
			t.Errorf("name %q = %d, want 400 saying %q", name, rec.Code, wantMessage)
		}
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestChildPagesAnswer404ForUnknownChildren(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	for _, path := range []string{"/children/99", "/children/abc"} {
		if rec := e.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
		for _, action := range []string{"", "/extra-minutes", "/command", "/grant", "/grant/end"} {
			if rec := e.post(path+action, url.Values{"minutes": {"5"}, "command": {"lock"}}); rec.Code != http.StatusNotFound {
				t.Errorf("POST %s%s = %d, want 404", path, action, rec.Code)
			}
		}
	}
}

func TestChildPageListsUseAfterTheTimeWasUpOfTheLastSevenBudgetDays(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "desktop", 1001, nil)
	e.pollAs(token,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-22", UsedMinutes: 90, OvertimeMinutes: 40}, // too old
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-23", UsedMinutes: 90, OvertimeMinutes: 3},
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-25", UsedMinutes: 90},
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 90, OvertimeMinutes: 5},
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", UsedMinutes: 10, OvertimeMinutes: 7},
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2027-01-05", UsedMinutes: 10, OvertimeMinutes: 9}) // a clock in the future

	page := e.get(e.childPath()).Body.String()

	want := `<li class="warning">2026-12-29: 12 min</li>
<li class="warning">2026-12-23: 3 min</li>
`
	if !strings.Contains(page, want) {
		t.Errorf("child page lacks %q:\n%s", want, page)
	}
	if got := strings.Count(page, `<li class="warning">`); got != 2 {
		t.Errorf("%d days with use after the time was up, want 2:\n%s", got, page)
	}
}

func TestChildPageHasNoUseAfterTheTimeWasUpSectionWithoutAny(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	if page := e.get(e.childPath()).Body.String(); strings.Contains(page, "After the time was up") {
		t.Errorf("child page has the section without any use:\n%s", page)
	}
}
