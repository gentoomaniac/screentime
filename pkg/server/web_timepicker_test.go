package server

import (
	"strings"
	"testing"
)

func TestEveryTimeFieldOfTheRulesCanOpenThePicker(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := e.annasForm()
	form.Set("allowed-mode-1", "selected")
	setWindows(form, "allowed", 1, "09:00-11:00")
	setWindows(form, "denied", 1, "12:00-12:30")
	e.post(e.childPath(), form)

	page := e.get(e.rulesPath()).Body.String()

	fields := strings.Count(page, `data-time-field`)
	if buttons := strings.Count(page, `data-pick-time aria-label="Pick a time: `); fields == 0 || buttons != fields {
		t.Errorf("%d time fields and %d buttons that open the picker", fields, buttons)
	}
	for _, want := range []string{
		`<div class="time-field" data-time-field data-label="Budget day starts at">`,
		`<div class="time-field" data-time-field data-label="Monday, allowed window, start">`,
		`<div class="time-field" data-time-field data-label="Monday, allowed window, end" data-end-of-day>`,
		`<div class="time-field" data-time-field data-label="Monday, blocked window, end" data-end-of-day>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the rules page lacks %q", want)
		}
	}
	// Only an end may be 24:00: the reset and every start are checked against the stricter pattern.
	if ends, patterns := strings.Count(page, "data-end-of-day>\n<input"), strings.Count(page, `|24:00"`); ends == 0 || patterns != ends {
		t.Errorf("%d fields that end a window and %d patterns that allow 24:00", ends, patterns)
	}
}

func TestThePickerIsOutsideTheFormSoItsFieldsAreNotPosted(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	page := e.get(e.rulesPath()).Body.String()

	rulesForm := between(t, page, `<form method="post" action="/children/1" class="rules-editor"`, "</form>")
	if strings.Contains(rulesForm, `name="hour"`) || strings.Contains(rulesForm, `name="minute"`) {
		t.Errorf("the picker's fields are inside the rules form:\n%s", rulesForm)
	}
	picker := between(t, page, `<dialog id="time-picker"`, "</dialog>")
	for _, want := range []string{`name="hour"`, `name="minute"`, `aria-label="Hour up"`, `aria-label="Minute down"`, `data-end-of-day`, `>OK</button>`} {
		if !strings.Contains(picker, want) {
			t.Errorf("the picker lacks %q:\n%s", want, picker)
		}
	}
	for _, other := range []string{e.childPath(), e.statisticsPath()} {
		if strings.Contains(e.get(other).Body.String(), `id="time-picker"`) {
			t.Errorf("%s has the picker, which only the rules need", other)
		}
	}
}

func TestAMistakeInATimeComesBackInTheFieldAsTyped(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := e.annasForm()
	form.Set("reset", "4am")

	page := e.post(e.childPath(), form).Body.String()

	if !strings.Contains(page, `name="reset" value="4am"`) {
		t.Errorf("the reset time does not come back as typed:\n%s", page)
	}
}
