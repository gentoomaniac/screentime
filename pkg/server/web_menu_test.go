package server

import (
	"strings"
	"testing"
)

func TestOverviewHasTheOverflowMenuWithoutEditRules(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	page := e.get("/").Body.String()

	menu := between(t, page, `<div class="menu-wrap"`, "</div>")
	for _, want := range []string{
		`<button type="button" class="circle transparent" id="menu-button-1" aria-haspopup="menu" aria-expanded="false" aria-controls="menu-1" aria-label="More actions for Anna">`,
		`<menu class="no-wrap" role="menu" id="menu-1" aria-labelledby="menu-button-1">`,
		`role="menuitem" tabindex="-1" data-opens="lock-1">Lock now…</button>`,
		`role="menuitem" tabindex="-1" data-opens="logout-1">Log out all sessions…</button>`,
	} {
		if !strings.Contains(menu, want) {
			t.Errorf("the menu lacks %q:\n%s", want, menu)
		}
	}
	if strings.Contains(menu, "Edit rules") || strings.Contains(menu, "/rules") {
		t.Errorf("the menu still offers the rules:\n%s", menu)
	}
	wantDialog(t, page, "lock-1", "/children/1/command", `name="command" value="lock"`)
	wantDialog(t, page, "logout-1", "/children/1/command", `name="command" value="logout"`)
}

// The name is the link keyboard and screen reader users get; the ring only widens the target for
// mouse and touch, so its visible "N min left" is not overridden by a label.
func TestOverviewCardLinksTheRingAsAPointerOnlyDuplicateOfTheName(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	page := e.get("/").Body.String()

	link := between(t, page, `<a class="child-time"`, "</a>")
	if !strings.HasPrefix(link, ` href="/children/1" tabindex="-1" aria-hidden="true">`) {
		t.Errorf("the ring is not a pointer-only link to the profile:\n%s", link)
	}
	for _, nested := range []string{"<a ", "<button", "<form", "<input"} {
		if strings.Contains(link, nested) {
			t.Errorf("the profile link holds %q:\n%s", nested, link)
		}
	}
	if !strings.Contains(page, `<h2 id="child-1"><a href="/children/1">Anna</a></h2>`) {
		t.Errorf("the name no longer links to the profile:\n%s", page)
	}
}
