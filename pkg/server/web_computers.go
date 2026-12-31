package server

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gentoomaniac/screentime/pkg/store"
)

type computersPage struct {
	page
	Computers []computerView
	Children  []string
}

type computerView struct {
	ID      int64
	Name    string
	Summary string
	Logins  []computerLoginView
}

type computerLoginView struct {
	ID       int64
	Child    string
	UID      uint32
	Budget   string
	IsAdmin  bool
	LastSeen string
}

// computerAddedPage is the one place the token is shown.
type computerAddedPage struct {
	page
	Name, Token, Fingerprint string
}

// formatSeen writes when a computer last reported a login, in the server's time zone.
func (w *Web) formatSeen(lastSeen time.Time) string {
	if lastSeen.IsZero() {
		return "never"
	}
	return lastSeen.In(w.location).Format("Mon 15:04")
}

func describeBudget(ownBudget []int) string {
	if ownBudget == nil {
		return "shared budget"
	}
	if !slices.ContainsFunc(ownBudget, func(minutes int) bool { return minutes != ownBudget[0] }) {
		return fmt.Sprintf("own budget of %d min a day", ownBudget[0])
	}
	return "own budget (Sunday to Saturday): " + joinInts(ownBudget)
}

// showComputers renders the computers page, with a message if a form on it was refused.
func (w *Web) showComputers(rw http.ResponseWriter, r *http.Request, csrf string, status int, problem string) {
	data := computersPage{page: w.loggedInPage(r, "computers", "Computers", csrf)}
	data.Error = problem
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		children, err := tx.Children()
		if err != nil {
			return err
		}
		childNames := map[int64]string{}
		for _, child := range children {
			childNames[child.ID] = child.Name
			data.Children = append(data.Children, child.Name)
		}
		computers, err := tx.Computers()
		if err != nil {
			return err
		}
		for _, computer := range computers {
			view := computerView{ID: computer.ID, Name: computer.Name, Summary: w.summaryOf(computer)}
			logins, err := tx.LoginsOfComputer(computer.ID)
			if err != nil {
				return err
			}
			for _, login := range logins {
				view.Logins = append(view.Logins, computerLoginView{
					ID:       login.ID,
					Child:    childNames[login.ChildID],
					UID:      login.UID,
					Budget:   describeBudget(login.OwnBudget),
					IsAdmin:  login.IsAdmin,
					LastSeen: w.formatSeen(login.LastSeen),
				})
			}
			data.Computers = append(data.Computers, view)
		}
		return nil
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.render(rw, status, "computers", data)
}

func (w *Web) computers(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.showComputers(rw, r, csrf, http.StatusOK, "")
}

// addComputer answers with the token and the certificate fingerprint right away instead of
// redirecting: the token is not stored, so this response is the only place it can be shown (and
// render keeps it out of caches).
func (w *Web) addComputer(rw http.ResponseWriter, r *http.Request, csrf string) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	var token, problem string
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		if name == "" {
			problem = "Give the computer a name."
			return nil
		}
		computers, err := tx.Computers()
		if err != nil {
			return err
		}
		if slices.ContainsFunc(computers, func(c store.Computer) bool { return c.Name == name }) {
			problem = fmt.Sprintf("There is a computer called %q already.", name)
			return nil
		}
		_, token, err = tx.AddComputer(name)
		return err
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	if problem != "" {
		w.showComputers(rw, r, csrf, http.StatusBadRequest, problem)
		return
	}
	w.render(rw, http.StatusOK, "computer_added", computerAddedPage{
		page:        w.loggedInPage(r, "computers", "Computer added", csrf),
		Name:        name,
		Token:       token,
		Fingerprint: w.fingerprint,
	})
}

func (w *Web) linkLogin(rw http.ResponseWriter, r *http.Request, csrf string) {
	computerID, ok := pathID(rw, r)
	if !ok {
		return
	}
	var problem, done string
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		computers, err := tx.Computers()
		if err != nil {
			return err
		}
		index := slices.IndexFunc(computers, func(c store.Computer) bool { return c.ID == computerID })
		if index < 0 {
			return store.ErrNotFound
		}
		uid, err := strconv.ParseUint(strings.TrimSpace(r.PostFormValue("uid")), 10, 32)
		if err != nil {
			problem = "The uid must be a number, like 1000."
			return nil
		}
		var ownBudget []int
		if text := r.PostFormValue("own-budget"); strings.TrimSpace(text) != "" {
			minutes, err := parseMinutes(text, minutesPerDay)
			if err != nil {
				problem = "Own budget: " + err.Error()
				return nil
			}
			ownBudget = slices.Repeat([]int{minutes}, 7)
		}
		logins, err := tx.LoginsOfComputer(computerID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(logins, func(l store.Login) bool { return l.UID == uint32(uid) }) {
			problem = fmt.Sprintf("Uid %d is linked on %s already; unlink it first.", uid, computers[index].Name)
			return nil
		}
		_, err = tx.LinkLogin(r.PostFormValue("child"), computers[index].Name, uint32(uid), ownBudget)
		if errors.Is(err, store.ErrNotFound) {
			problem = "Pick one of the children."
			return nil
		}
		done = fmt.Sprintf("Linked uid %d on %s to %s", uid, computers[index].Name, r.PostFormValue("child"))
		return err
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	if problem != "" {
		w.showComputers(rw, r, csrf, http.StatusBadRequest, problem)
		return
	}
	w.redirectWithFlash(rw, r, "/computers", done)
}

func (w *Web) unlinkLogin(rw http.ResponseWriter, r *http.Request, _ string) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error { return tx.UnlinkLogin(id) })
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.redirectWithFlash(rw, r, "/computers", "Unlinked the login; its used minutes are forgotten")
}

func (w *Web) removeComputer(rw http.ResponseWriter, r *http.Request, _ string) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error { return tx.RemoveComputer(id) })
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.redirectWithFlash(rw, r, "/computers", "Removed the computer and its logins")
}
