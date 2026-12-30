package server

import (
	"io/fs"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// inlineScript matches what a strict CSP would refuse: event handler attributes, javascript: URLs
// and script elements without a src.
var inlineScript = regexp.MustCompile(`(?i)\son[a-z]+\s*=|javascript:|<script\b[^>]*>`)

func TestNoPageUsesTheBrowsersConfirmOrInlineScript(t *testing.T) {
	entries, err := fs.ReadDir(templateFS, "templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		text, err := fs.ReadFile(templateFS, "templates/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "confirm(") {
			t.Errorf("%s calls confirm(): dialogs are our own", entry.Name())
		}
		for _, found := range inlineScript.FindAllString(string(text), -1) {
			if !strings.HasPrefix(found, "<script") || !strings.Contains(found, " src=") {
				t.Errorf("%s contains %q: scripts live in static files", entry.Name(), found)
			}
		}
	}
}

// wantDialog checks that the page has a confirmation dialog named id that posts to action, with
// Cancel focused first, the texts, and a button that opens it.
func wantDialog(t *testing.T, page, id, action string, wants ...string) {
	t.Helper()
	_, rest, found := strings.Cut(page, `<dialog id="`+id+`"`)
	if !found {
		t.Errorf("no dialog %q in:\n%s", id, page)
		return
	}
	dialog, _, _ := strings.Cut(rest, "</dialog>")
	wants = append(wants, `<form method="post" action="`+action+`">`, `data-closes autofocus>Cancel</button>`, `name="csrf"`)
	for _, want := range wants {
		if !strings.Contains(dialog, want) {
			t.Errorf("dialog %q lacks %q:\n%s", id, want, dialog)
		}
	}
	if !strings.Contains(page, `data-opens="`+id+`"`) {
		t.Errorf("nothing opens dialog %q", id)
	}
}

func TestChildPageAsksBeforeLockingLoggingOutEndingAnUnlockAndTurningStatisticsOff(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}, "counts": {"1"}})

	page := e.get(e.childPath()).Body.String()

	wantDialog(t, page, "lock-1", `/children/1/command`, `name="command" value="lock"`,
		"Lock Anna now?", "A one-off command, delivered when the computer next checks in.")
	wantDialog(t, page, "logout-1", `/children/1/command`, `name="command" value="logout"`,
		"Ends all of Anna&#39;s sessions on every computer; unsaved work is lost.")
	wantDialog(t, page, "end-grant-1", `/children/1/grant/end`, "End Anna&#39;s unlock?")
	wantDialog(t, e.get(e.statisticsPath()).Body.String(), "statistics-off-1", `/children/1/statistics`, `name="statistics" value="off"`,
		"Deletes the history of Anna&#39;s use older than yesterday&#39;s budget day")
}

func TestOverviewAsksBeforeEndingAnUnlock(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.post(e.childPath()+"/grant", url.Values{"span": {"60"}})

	wantDialog(t, e.get("/").Body.String(), "end-grant-1", `/children/1/grant/end`, "End Anna&#39;s unlock?")
}

func TestComputersPageAsksBeforeUnlinkingAndRemoving(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.addComputer("desktop")
	login := e.link("Anna", "desktop", 1000, nil)

	page := e.get("/computers").Body.String()

	wantDialog(t, page, "unlink-"+strconv.FormatInt(login.ID, 10), "/logins/"+strconv.FormatInt(login.ID, 10)+"/unlink",
		"Unlink Anna&#39;s login?", "deletes the use it reported for Anna")
	wantDialog(t, page, "remove-computer-1", `/computers/1/remove`, "Remove desktop?", "deletes the use it reported")
}

func TestSettingsAsksBeforeRemovingADevice(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.subscribe(subscription(t, "https://push.example/abc"))
	id := strconv.FormatInt(e.pushSubscriptions()[0].ID, 10)

	wantDialog(t, e.get("/settings").Body.String(), "remove-device-"+id, "/push/"+id+"/remove",
		"Remove Chrome on Android?", "It gets no more notifications.")
}
