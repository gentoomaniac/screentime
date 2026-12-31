package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var currentTab = regexp.MustCompile(`<a href="(/children/1[a-z/]*)" aria-current="page">([A-Za-z]+)</a>`)

// headerButtons are the actions the profile shows above every tab, none of them in a menu.
var headerButtons = []string{
	`data-opens="minutes-1">Add minutes…</button>`,
	`data-opens="unlock-1">Unlock…</button>`,
	`data-opens="lock-1">Lock now…</button>`,
	`data-opens="logout-1">Log out all sessions…</button>`,
}

func TestProfileTabsAreLinksAndMarkTheCurrentOne(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	for path, wantTab := range map[string]string{e.childPath(): "Statistics", e.rulesPath(): "Rules"} {
		page := e.get(path).Body.String()
		tabs := between(t, page, `<nav class="tabs"`, "</nav>")
		for _, link := range []string{`href="/children/1"`, `href="/children/1/rules"`} {
			if !strings.Contains(tabs, link) {
				t.Errorf("GET %s: the tabs lack %s", path, link)
			}
		}
		if strings.Contains(tabs, "Today") {
			t.Errorf("GET %s: the tabs still have Today:\n%s", path, tabs)
		}
		current := currentTab.FindAllStringSubmatch(page, -1)
		if len(current) != 1 || current[0][1] != path || current[0][2] != wantTab {
			t.Errorf("GET %s marks %v as current, want only %s at %s", path, current, wantTab, path)
		}
	}
}

func TestEachTabShowsOnlyItsOwnContent(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(10, "desk")

	rules, charts, statisticsSetting := `data-rules-form`, `<svg class="chart"`, `data-opens="statistics-off-1"`
	for path, wants := range map[string]map[string]bool{
		e.childPath(): {rules: false, charts: true, statisticsSetting: true},
		e.rulesPath(): {rules: true, charts: false, statisticsSetting: false},
	} {
		page := e.get(path).Body.String()
		for marker, want := range wants {
			if got := strings.Contains(page, marker); got != want {
				t.Errorf("GET %s: contains %s = %v, want %v", path, marker, got, want)
			}
		}
	}
}

func TestEveryTabHasTheHeaderWithAllActionsVisible(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 60, "")
	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}})

	for _, path := range []string{e.childPath(), e.rulesPath()} {
		page := e.get(path).Body.String()
		head := between(t, page, `<section class="profile-head"`, "</section>")
		for _, want := range append([]string{"min used today", "Unlocked until", `data-opens="end-grant-1">End…`, "Anna asks for"}, headerButtons...) {
			if !strings.Contains(head, want) {
				t.Errorf("GET %s: the header lacks %q:\n%s", path, want, head)
			}
		}
		if strings.Contains(page, "data-menu") {
			t.Errorf("GET %s hides actions in a menu", path)
		}
		wantDialog(t, page, "lock-1", "/children/1/command", `name="command" value="lock"`)
		wantDialog(t, page, "logout-1", "/children/1/command", `name="command" value="logout"`)
	}
}

func TestTheHeaderStaysWithStatisticsOff(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.post(e.statisticsPath(), url.Values{"statistics": {"off"}})

	page := e.get(e.childPath()).Body.String()

	for _, want := range append([]string{`name="statistics" value="on"`, "min used today"}, headerButtons...) {
		if !strings.Contains(page, want) {
			t.Errorf("the profile with statistics off lacks %q:\n%s", want, page)
		}
	}
}

func TestOldStatisticsAddressLeadsToTheProfileKeepingTheRange(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	wantRedirect(t, e.get(e.statisticsPath()+"?range=7d"), e.childPath()+"?range=7d")
	wantRedirect(t, e.get(e.statisticsPath()), e.childPath())
	if rec := e.get(e.childPath() + "?range=2d"); rec.Code != http.StatusBadRequest {
		t.Errorf("a wrong range on the profile = %d, want 400", rec.Code)
	}
}

func TestThePushAddressStillOpensTheReviewAlone(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.askForTime("r1", 60, "")

	page := e.get(reviewPath).Body.String()

	if !strings.Contains(page, `name="request" value="r1"`) || strings.Contains(page, `<nav class="tabs"`) {
		t.Errorf("the push address does not show the review alone:\n%s", page)
	}
}

func TestARefusedChangeIsShownOnTheTabItCameFrom(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(10, "desk")
	badRules := e.annasForm()
	badRules.Set("grace", "-1")

	for path, test := range map[string]struct {
		form    url.Values
		wantTab string
	}{
		e.childPath():                    {badRules, "Rules"},
		e.statisticsPath():               {url.Values{"statistics": {"maybe"}}, "Statistics"},
		e.childPath() + "/extra-minutes": {url.Values{"minutes": {"0"}}, "Statistics"},
	} {
		rec := e.post(path, test.form)
		current := currentTab.FindAllStringSubmatch(rec.Body.String(), -1)
		if rec.Code != http.StatusBadRequest || len(current) != 1 || current[0][2] != test.wantTab {
			t.Errorf("POST %s = %d with current tab %v, want 400 on %s", path, rec.Code, current, test.wantTab)
		}
	}
	if rec := e.post(e.childPath()+"/extra-minutes", url.Values{"minutes": {"0"}}); !strings.Contains(rec.Body.String(), `<svg class="chart"`) {
		t.Errorf("a refused Add minutes shows the Statistics tab without its graphs:\n%s", rec.Body)
	}
}
