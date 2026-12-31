package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// between returns what is between the first start and the next end in text.
func between(t *testing.T, text, start, end string) string {
	t.Helper()
	_, after, found := strings.Cut(text, start)
	if !found {
		t.Fatalf("no %q in:\n%s", start, text)
	}
	got, _, found := strings.Cut(after, end)
	if !found {
		t.Fatalf("no %q after %q in:\n%s", end, start, text)
	}
	return got
}

func TestAddComputerShowsTokenAndFingerprintOnce(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()

	rec := e.post("/computers", url.Values{"name": {" desktop "}})
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("response = %d, cache control %q; want 200, no-store", rec.Code, rec.Header().Get("Cache-Control"))
	}
	page := rec.Body.String()
	token := between(t, page, "Token:<br><code>", "</code>")
	if fingerprint := between(t, page, "fingerprint:<br><code>", "</code>"); fingerprint != "AB:CD" {
		t.Errorf("fingerprint = %q, want AB:CD", fingerprint)
	}

	want := before
	want.Computers = []store.Computer{{ID: 1, Name: "desktop"}}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after adding the computer (-want +got):\n%s", diff)
	}
	e.inTx(func(tx *store.Tx) error {
		if computer, err := tx.ComputerByToken(token); err != nil || computer.Name != "desktop" {
			t.Errorf("the shown token finds %+v, %v; want the computer", computer, err)
		}
		return nil
	})
	for _, path := range []string{"/computers", "/"} {
		if strings.Contains(e.get(path).Body.String(), token) {
			t.Errorf("%s shows the token again", path)
		}
	}
}

func TestAddComputerRefusesEmptyAndDuplicateNames(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.addComputer("desktop")
	before := e.dump()
	for name, wantMessage := range map[string]string{"": "Give the computer a name", " ": "Give the computer a name", "desktop": "There is a computer called"} {
		rec := e.post("/computers", url.Values{"name": {name}})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantMessage) {
			t.Errorf("name %q = %d, want 400 saying %q", name, rec.Code, wantMessage)
		}
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestLinkLogin(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")
	before := e.dump()
	path := fmt.Sprintf("/computers/%d/logins", computer.ID)

	wantRedirect(t, e.post(path, url.Values{"uid": {"1000"}, "child": {"Anna"}, "own-budget": {""}}), "/computers")
	wantRedirect(t, e.post(path, url.Values{"uid": {" 1001 "}, "child": {"Anna"}, "own-budget": {"45"}}), "/computers")

	want := before
	want.Logins = []store.Login{
		{ID: 1, ChildID: e.anna.ID, ComputerID: computer.ID, UID: 1000},
		{ID: 2, ChildID: e.anna.ID, ComputerID: computer.ID, UID: 1001, OwnBudget: []int{45, 45, 45, 45, 45, 45, 45}},
	}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after linking (-want +got):\n%s", diff)
	}
}

func TestLinkLoginRefusesMistakes(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	before := e.dump()
	path := fmt.Sprintf("/computers/%d/logins", computer.ID)

	for name, test := range map[string]struct {
		form        url.Values
		wantMessage string
	}{
		"uid is no number":        {url.Values{"uid": {"anna"}, "child": {"Anna"}}, "The uid must be a number"},
		"uid is negative":         {url.Values{"uid": {"-1"}, "child": {"Anna"}}, "The uid must be a number"},
		"uid too big":             {url.Values{"uid": {"4294967296"}, "child": {"Anna"}}, "The uid must be a number"},
		"uid is already linked":   {url.Values{"uid": {"1000"}, "child": {"Anna"}}, "Uid 1000 is linked on desktop already"},
		"no such child":           {url.Values{"uid": {"1001"}, "child": {"Ben"}}, "Pick one of the children"},
		"own budget is no number": {url.Values{"uid": {"1001"}, "child": {"Anna"}, "own-budget": {"lots"}}, "Own budget:"},
		"own budget too big":      {url.Values{"uid": {"1001"}, "child": {"Anna"}, "own-budget": {"1441"}}, "Own budget:"},
	} {
		rec := e.post(path, test.form)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), test.wantMessage) {
			t.Errorf("%s: response = %d, want 400 saying %q", name, rec.Code, test.wantMessage)
		}
	}
	if rec := e.post("/computers/99/logins", url.Values{"uid": {"1001"}, "child": {"Anna"}}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown computer = %d, want 404", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestUnlinkLoginKeepsTheOthers(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	first := e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "desktop", 1001, nil)
	e.pollAs(token,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 20, OvertimeMinutes: 5},
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", UsedMinutes: 20, OvertimeMinutes: 7})
	before := e.dump()

	wantRedirect(t, e.post(fmt.Sprintf("/logins/%d/unlink", first.ID), url.Values{}), "/computers")

	want := before
	want.Logins = []store.Login{{ID: 2, ChildID: e.anna.ID, ComputerID: computer.ID, UID: 1001, LastSeen: e.now}}
	want.Overtime = map[string]map[string]int{"Anna": {"2026-12-29": 7}}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after unlinking (-want +got):\n%s", diff)
	}
}

func TestRemoveComputerKeepsTheOthersAndKillsItsToken(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	desktop, desktopToken := e.addComputer("desktop")
	laptop, laptopToken := e.addComputer("laptop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "laptop", 1001, nil)
	before := e.dump()

	wantRedirect(t, e.post(fmt.Sprintf("/computers/%d/remove", desktop.ID), url.Values{}), "/computers")

	want := before
	want.Computers = []store.Computer{laptop}
	want.Logins = []store.Login{{ID: 2, ChildID: e.anna.ID, ComputerID: laptop.ID, UID: 1001}}
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after removing the desktop (-want +got):\n%s", diff)
	}
	e.inTx(func(tx *store.Tx) error {
		if _, err := tx.ComputerByToken(desktopToken); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("the removed computer's token still works: %v", err)
		}
		return nil
	})
	if got := e.pollAs(laptopToken); len(got.Logins) != 1 {
		t.Errorf("laptop poll = %v, want its one login", got)
	}
}

func TestComputersPageListsLoginsWithAdminWarning(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.link("Anna", "desktop", 1001, []int{30, 30, 30, 30, 30, 30, 30})
	e.pollAs(token, &screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", IsAdmin: true})

	page := e.get("/computers").Body.String()
	for _, want := range []string{
		`<h2><a href="/computers/1">desktop</a></h2>`, "uid 1000: Anna", "shared budget", "own budget of 30 min a day",
		"can get around the limits", "last seen Tue 12:00", "last seen never",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("computers page lacks %q:\n%s", want, page)
		}
	}
	if got := strings.Count(page, "can get around the limits"); got != 1 {
		t.Errorf("%d admin warnings, want 1", got)
	}
}

func TestComputerPagesNeedALogin(t *testing.T) {
	e := newWebEnv(t)
	before := e.dump()
	for _, req := range []request{
		{method: http.MethodGet, path: "/computers"},
		{method: http.MethodGet, path: "/computers/1"},
		{method: http.MethodPost, path: "/computers", form: url.Values{"name": {"x"}}},
		{method: http.MethodPost, path: "/computers/1/remove", form: url.Values{}},
		{method: http.MethodPost, path: "/logins/1/unlink", form: url.Values{}},
		{method: http.MethodPost, path: "/children", form: url.Values{"name": {"x"}}},
	} {
		wantRedirect(t, e.serve(req), "/login")
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}
