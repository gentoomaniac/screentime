package server

import (
	"net/http"
	"time"

	"github.com/gentoomaniac/screentime/pkg/store"
)

// loginIsOnWithin is how recently a computer must have reported a login for it to count as on.
const loginIsOnWithin = 2 * time.Minute

type overviewPage struct {
	page
	Children []childOverview
}

type childOverview struct {
	ID   int64
	Name string
	// Budget is today's shared budget with the added minutes, Left what remains of it.
	Used, Budget, Left int
	// Overtime is what all the child's logins used today while not allowed to be used.
	Overtime int
	Grant    grantControls
	// Request is the child's pending request for more time, nil if none.
	Request *requestView
	Logins  []loginOverview
}

type loginOverview struct {
	Computer string
	UID      uint32
	On       bool
	IsAdmin  bool
	LastSeen string
	// OwnBudget is set for a login that does not count toward the shared budget; the numbers
	// are then its own.
	OwnBudget          bool
	Used, Budget, Left int
}

func (w *Web) overview(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.showOverview(rw, r, csrf, http.StatusOK, "")
}

// showOverview renders the overview, with a message if a form on it was refused.
func (w *Web) showOverview(rw http.ResponseWriter, r *http.Request, csrf string, status int, problem string) {
	data := overviewPage{page: w.loggedInPage(r, "overview", "Overview", csrf)}
	data.Error = problem
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		var err error
		data.Children, err = w.childOverviews(tx, csrf)
		return err
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.render(rw, status, "overview", data)
}

func (w *Web) childOverviews(tx *store.Tx, csrf string) ([]childOverview, error) {
	now := w.now()
	children, err := tx.Children()
	if err != nil {
		return nil, err
	}
	computers, err := tx.Computers()
	if err != nil {
		return nil, err
	}
	computerNames := map[int64]string{}
	for _, computer := range computers {
		computerNames[computer.ID] = computer.Name
	}
	logins, err := tx.Logins()
	if err != nil {
		return nil, err
	}

	var overviews []childOverview
	for _, child := range children {
		// A login-less "login" of the child is its shared budget.
		input, status, err := budgetStatus(tx, child, store.Login{ChildID: child.ID}, w.location, now)
		if err != nil {
			return nil, err
		}
		overtime, err := tx.OvertimeMinutes(child.ID, status.BudgetDay, status.BudgetDay)
		if err != nil {
			return nil, err
		}
		request, err := w.requestViewOf(tx, child, csrf)
		if err != nil {
			return nil, err
		}
		overview := childOverview{
			ID:     child.ID,
			Name:   child.Name,
			Used:   input.UsedMinutes,
			Budget: input.Rules.BudgetMinutes[status.BudgetWeekday] + input.ExtraMinutes,
			Left:   status.MinutesLeft,
			// Absent from the map means none.
			Overtime: overtime[status.BudgetDay],
			Grant:    w.grantControlsFor(csrf, child.ID, input, status),
			Request:  request,
		}
		for _, login := range logins {
			if login.ChildID != child.ID {
				continue
			}
			item := loginOverview{
				Computer:  computerNames[login.ComputerID],
				UID:       login.UID,
				On:        now.Sub(login.LastSeen) <= loginIsOnWithin,
				IsAdmin:   login.IsAdmin,
				OwnBudget: login.OwnBudget != nil,
				LastSeen:  w.formatSeen(login.LastSeen),
			}
			if item.OwnBudget {
				ownInput, ownStatus, err := budgetStatus(tx, child, login, w.location, now)
				if err != nil {
					return nil, err
				}
				item.Used = ownInput.UsedMinutes
				item.Budget = ownInput.Rules.BudgetMinutes[ownStatus.BudgetWeekday]
				item.Left = ownStatus.MinutesLeft
			}
			overview.Logins = append(overview.Logins, item)
		}
		overviews = append(overviews, overview)
	}
	return overviews, nil
}
