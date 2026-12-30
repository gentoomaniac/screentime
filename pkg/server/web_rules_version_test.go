package server

import (
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// versionOfPage is the version the rules form of a page carries.
func versionOfPage(t *testing.T, page string) string {
	t.Helper()
	match := regexp.MustCompile(`<input type="hidden" name="version" value="([0-9a-f]+)">`).FindStringSubmatch(page)
	if match == nil {
		t.Fatalf("the rules form carries no version: %s", page)
	}
	return match[1]
}

func TestRulesFormCarriesTheVersionOfTheStoredRules(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	before := versionOfPage(t, e.get(e.rulesPath()).Body.String())
	if again := versionOfPage(t, e.get(e.rulesPath()).Body.String()); again != before {
		t.Errorf("the version changed without a save: %s, then %s", before, again)
	}
	form := e.annasForm()
	form.Set("budget-1", "45")
	wantRedirect(t, e.post(e.childPath(), form), e.rulesPath())

	if after := versionOfPage(t, e.get(e.rulesPath()).Body.String()); after == before {
		t.Error("the version stayed the same after the rules changed")
	}
}

func TestSaveFromAStalePageIsRefusedAndKeepsTheDraft(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	// Both parents load the page, then the first saves.
	staleForm := e.annasForm()
	firstForm := e.annasForm()
	firstForm.Set("budget-1", "45")
	wantRedirect(t, e.post(e.childPath(), firstForm), e.rulesPath())
	saved := e.dump()

	staleForm.Set("budget-1", "200")
	staleForm.Set("reset", "05:15")
	rec := e.post(e.childPath(), staleForm)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("stale save = %d, want 400", rec.Code)
	}
	page := rec.Body.String()
	if want := "Someone else changed Anna&#39;s rules meanwhile; your changes are shown, check and save again"; !strings.Contains(page, want) {
		t.Errorf("the page does not say %q", want)
	}
	for _, kept := range []string{`value="200"`, `value="05:15"`} {
		if !strings.Contains(page, kept) {
			t.Errorf("the draft lost %s", kept)
		}
	}
	if diff := cmp.Diff(saved, e.dump()); diff != "" {
		t.Errorf("a stale save changed the store (-want +got):\n%s", diff)
	}

	// The refused page is for saving again: it now carries the current version.
	staleForm.Set("version", versionOfPage(t, page))
	wantRedirect(t, e.post(e.childPath(), staleForm), e.rulesPath())
}

func TestSaveWithoutAVersionIsRefused(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()
	form := e.annasForm()
	form.Del("version")
	form.Set("budget-1", "45")

	if rec := e.post(e.childPath(), form); rec.Code != http.StatusBadRequest {
		t.Errorf("save without a version = %d, want 400", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("the store changed (-want +got):\n%s", diff)
	}
}

func TestTwoParentsSavingAtOnceOnlyOneWins(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	const parents = 8
	forms := make([]map[string][]string, parents)
	for i := range forms {
		forms[i] = e.annasForm()
		forms[i]["budget-1"] = []string{string(rune('1'+i)) + "0"}
	}

	var saved atomic.Int32
	var wg sync.WaitGroup
	for _, form := range forms {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := e.post(e.childPath(), form); rec.Code == http.StatusSeeOther {
				saved.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := saved.Load(); got != 1 {
		t.Errorf("%d of %d saves from the same page went through, want 1", got, parents)
	}
}
