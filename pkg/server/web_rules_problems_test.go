package server

import (
	"strings"
	"testing"
)

func TestRefusedRulesLinkEveryMistakeToItsField(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := e.annasForm()
	form.Set("reset", "25:00")
	form.Set("warning", "ten")
	form.Set("grace", "-1")
	form.Set("budget-3", "lots")
	form.Set("allowed-mode-2", "selected") // without a window
	setWindows(form, "denied", 6, "11:00-09:00")

	page := e.post(e.childPath(), form).Body.String()

	for _, field := range []string{"reset", "warning", "grace", "budget-3"} {
		if !strings.Contains(page, `aria-invalid="true" aria-describedby="`+field+`-error"`) {
			t.Errorf("the %s field is not marked invalid and described by its message", field)
		}
	}
	for _, group := range []string{"allowed-2", "denied-6"} {
		if !strings.Contains(page, `<fieldset class="times" aria-describedby="`+group+`-error">`) {
			t.Errorf("the %s windows are not described by their message", group)
		}
	}
	for _, id := range []string{"reset", "warning", "grace", "budget-3", "allowed-2", "denied-6"} {
		if !strings.Contains(page, `<p class="error-text" id="`+id+`-error">`) {
			t.Errorf("no message with the id %s-error", id)
		}
	}
	if got := strings.Count(page, `aria-invalid="true"`); got != 4 {
		t.Errorf("%d fields marked invalid, want the 4 with a mistake", got)
	}
}

func TestSavedRulesMarkNothingInvalid(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	page := e.get(e.rulesPath()).Body.String()
	for _, unwanted := range []string{"aria-invalid", `id="budget-0-error"`, `<fieldset class="times" aria-describedby`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("a page of saved rules contains %q", unwanted)
		}
	}
}
