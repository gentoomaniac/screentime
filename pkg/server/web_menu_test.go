package server

import (
	"strings"
	"testing"
)

func TestOverviewAndChildPageHaveTheOverflowMenu(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	for _, path := range []string{"/", e.childPath()} {
		page := e.get(path).Body.String()
		menu := between(t, page, `<div class="menu-wrap"`, "</div>")
		for _, want := range []string{
			`<button type="button" class="circle transparent" id="menu-button-1" aria-haspopup="menu" aria-expanded="false" aria-controls="menu-1" aria-label="More actions for Anna">`,
			`<menu class="no-wrap" role="menu" id="menu-1" aria-labelledby="menu-button-1">`,
			`<a role="menuitem" tabindex="-1" href="/children/1#rules">Edit rules</a>`,
			`role="menuitem" tabindex="-1" data-opens="lock-1">Lock now…</button>`,
			`role="menuitem" tabindex="-1" data-opens="logout-1">Log out all sessions…</button>`,
		} {
			if !strings.Contains(menu, want) {
				t.Errorf("GET %s: the menu lacks %q:\n%s", path, want, menu)
			}
		}
		wantDialog(t, page, "lock-1", "/children/1/command", `name="command" value="lock"`)
		wantDialog(t, page, "logout-1", "/children/1/command", `name="command" value="logout"`)
	}
}

func TestChildPageHasTheRulesToLinkTo(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()

	if page := e.get(e.childPath()).Body.String(); !strings.Contains(page, `<section id="rules">`) {
		t.Errorf("the child page has nothing for #rules to lead to:\n%s", page)
	}
}
