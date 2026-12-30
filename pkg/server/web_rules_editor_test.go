package server

import (
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

func TestRulesEditorListsTheDaysMondayFirst(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	page := e.get(e.rulesPath()).Body.String()

	var order []string
	for _, match := range regexp.MustCompile(`data-day="\d" data-day-name="(\w+)"`).FindAllStringSubmatch(page, -1) {
		order = append(order, match[1])
	}
	if got := strings.Join(order, " "); got != "Monday Tuesday Wednesday Thursday Friday Saturday Sunday" {
		t.Errorf("days = %s", got)
	}
	for _, want := range []string{`data-saved-url="/children/1/rules"`, `data-day-summaries`, `data-reset-draft`, `data-draft-status`} {
		if !strings.Contains(page, want) {
			t.Errorf("the rules page lacks %q", want)
		}
	}
	if strings.Contains(page, "data-unsaved") || strings.Contains(page, "data-problem") {
		t.Error("a page of saved rules claims unsaved changes or a mistake")
	}
}

func TestRefusedRulesMarkTheDaysWithMistakesAndTheUnsavedDraft(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := e.annasForm()
	form.Set("budget-3", "lots")                 // Wednesday
	setWindows(form, "denied", 6, "11:00-09:00") // Saturday

	page := e.post(e.childPath(), form).Body.String()

	if !strings.Contains(page, "data-unsaved") {
		t.Error("a refused form does not say that its draft is unsaved")
	}
	var marked []string
	for _, match := range regexp.MustCompile(`data-day-name="(\w+)" data-problem`).FindAllStringSubmatch(page, -1) {
		marked = append(marked, match[1])
	}
	if got := strings.Join(marked, " "); got != "Wednesday Saturday" {
		t.Errorf("days marked with a mistake = %q, want Wednesday Saturday", got)
	}
}

func TestCopyDayDialogOffersEveryDayAndWhatToCopyOutsideTheForm(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	page := e.get(e.rulesPath()).Body.String()

	rulesForm := between(t, page, `<form method="post" action="/children/1" class="rules-editor"`, "</form>")
	if strings.Contains(rulesForm, `name="target"`) || strings.Contains(rulesForm, `name="what"`) {
		t.Error("the copy dialog's fields are inside the rules form, so they would be posted")
	}
	dialog := between(t, page, `<dialog id="copy-day"`, "</dialog>")
	if got := strings.Count(dialog, `name="target" value=`); got != 7 {
		t.Errorf("%d days to copy to, want 7", got)
	}
	if regexp.MustCompile(`name="target"[^>]*checked`).MatchString(dialog) {
		t.Error("a target day is ticked at the start")
	}
	for _, want := range []string{`name="what" value="budget" checked`, `name="what" value="windows" checked`, `data-position="6"> Sunday`} {
		if !strings.Contains(dialog, want) {
			t.Errorf("the copy dialog lacks %q:\n%s", want, dialog)
		}
	}
	if got := strings.Count(rulesForm, "data-copy-day>"); got != 7 {
		t.Errorf("%d Copy buttons, want one per day", got)
	}
}

func TestAllDayIgnoresTheAllowedWindowsPostedWithIt(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := e.annasForm()
	form.Set("allowed-mode-2", "selected")
	setWindows(form, "allowed", 2, "09:00-11:00")
	wantRedirect(t, e.post(e.childPath(), form), e.rulesPath())

	form.Set("version", e.annasForm().Get("version")) // the first save changed the rules
	form.Set("allowed-mode-2", "all")                 // the window rows are still posted, as a form that was not cleaned up would
	wantRedirect(t, e.post(e.childPath(), form), e.rulesPath())

	want := e.dump()
	want.Children = []store.Child{e.anna}
	want.Children[0].Rules.Allowed = make([][]rules.Window, 7)
	want.Children[0].Rules.BudgetMinutes = []int{120, 120, 120, 120, 120, 120, 120}
	want.Children[0].WarningMinutes = []int{10, 2}
	want.Children[0].GraceMinutes = 10
	if diff := cmp.Diff(want, e.dump()); diff != "" {
		t.Errorf("store after All day with windows posted (-want +got):\n%s", diff)
	}
}
