package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var currentTab = regexp.MustCompile(`<a href="(/children/1[a-z/]*)" aria-current="page">([A-Za-z]+)</a>`)

func TestChildPageTabsAreLinksAndMarkTheCurrentOne(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	for path, wantTab := range map[string]string{e.childPath(): "Today", e.rulesPath(): "Rules", e.statisticsPath(): "Statistics"} {
		page := e.get(path).Body.String()
		tabs := between(t, page, `<nav class="tabs"`, "</nav>")
		for _, link := range []string{`href="/children/1"`, `href="/children/1/rules"`, `href="/children/1/statistics"`} {
			if !strings.Contains(tabs, link) {
				t.Errorf("GET %s: the tabs lack %s", path, link)
			}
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

	today, rules, charts, statisticsSetting := `data-opens="minutes-1"`, `data-rules-form`, `<svg class="chart"`, `data-opens="statistics-off-1"`
	for path, wants := range map[string]map[string]bool{
		e.childPath():      {today: true, rules: false, charts: false, statisticsSetting: false},
		e.rulesPath():      {today: false, rules: true, charts: false, statisticsSetting: false},
		e.statisticsPath(): {today: false, rules: false, charts: true, statisticsSetting: true},
	} {
		page := e.get(path).Body.String()
		for marker, want := range wants {
			if got := strings.Contains(page, marker); got != want {
				t.Errorf("GET %s: contains %s = %v, want %v", path, marker, got, want)
			}
		}
	}
}

func TestOldStatisticsAddressesLeadToTheStatisticsTab(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	wantRedirect(t, e.get(e.childPath()+"?range=7d"), e.statisticsPath()+"?range=7d")
	if rec := e.get(e.statisticsPath() + "?range=2d"); rec.Code != http.StatusBadRequest {
		t.Errorf("a wrong range on Statistics = %d, want 400", rec.Code)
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
	badRules := e.annasForm()
	badRules.Set("grace", "-1")

	for path, test := range map[string]struct {
		form    url.Values
		wantTab string
	}{
		e.childPath():                    {badRules, "Rules"},
		e.statisticsPath():               {url.Values{"statistics": {"maybe"}}, "Statistics"},
		e.childPath() + "/extra-minutes": {url.Values{"minutes": {"0"}}, "Today"},
	} {
		rec := e.post(path, test.form)
		current := currentTab.FindAllStringSubmatch(rec.Body.String(), -1)
		if rec.Code != http.StatusBadRequest || len(current) != 1 || current[0][2] != test.wantTab {
			t.Errorf("POST %s = %d with current tab %v, want 400 on %s", path, rec.Code, current, test.wantTab)
		}
	}
}
