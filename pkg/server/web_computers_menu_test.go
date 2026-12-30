package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestComputersPageHasAMenuPerComputerAndPerLogin(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.addComputer("desktop")
	e.addComputer("laptop")
	login := e.link("Anna", "desktop", 1000, nil)

	page := e.get("/computers").Body.String()

	if got := strings.Count(page, `<div class="menu-wrap" data-menu`); got != 3 {
		t.Errorf("%d menus, want one per computer and login (3)", got)
	}
	computerMenu := between(t, page, `<menu class="no-wrap" role="menu" id="menu-computer-1"`, "</menu>")
	for _, want := range []string{`data-opens="link-login-1">Link login…</button>`, `data-opens="remove-computer-1">Remove computer…</button>`} {
		if !strings.Contains(computerMenu, want) {
			t.Errorf("the menu of the computer lacks %q:\n%s", want, computerMenu)
		}
	}
	loginMenu := between(t, page, fmt.Sprintf(`<menu class="no-wrap" role="menu" id="menu-login-%d"`, login.ID), "</menu>")
	if want := fmt.Sprintf(`data-opens="unlink-%d">Unlink…</button>`, login.ID); !strings.Contains(loginMenu, want) {
		t.Errorf("the menu of the login lacks %q:\n%s", want, loginMenu)
	}
	for _, want := range []string{
		`id="menu-button-computer-1" aria-haspopup="menu" aria-expanded="false" aria-controls="menu-computer-1" aria-label="More actions for desktop"`,
		`aria-label="More actions for uid 1000 (Anna)"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the computers page lacks %q", want)
		}
	}
}

func TestLinkLoginIsADialogThatPostsTheSameFields(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.addComputer("desktop")

	page := e.get("/computers").Body.String()

	dialog := between(t, page, `<dialog id="link-login-1"`, "</dialog>")
	for _, want := range []string{
		`<form method="post" action="/computers/1/logins">`, `name="csrf"`, `name="uid"`, `<option>Anna</option>`, `name="own-budget"`,
		`data-closes>Cancel</button>`, `<button>Link login</button>`,
	} {
		if !strings.Contains(dialog, want) {
			t.Errorf("the link dialog lacks %q:\n%s", want, dialog)
		}
	}
}
