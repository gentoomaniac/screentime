package server

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// loginIsOnWithin is how recently a computer must have reported a login for it to count as on.
const loginIsOnWithin = 2 * time.Minute

// The states of the time-left ring, which the page shows by colour, icon and text together.
const (
	ringOK      = "ok"
	ringWarning = "warning" // at or below the first warning minute
	ringOut     = "out"     // use is not allowed now
)

// ringRadius is the radius of the ring in the 100 x 100 box of its SVG.
const ringRadius = 42

type overviewPage struct {
	page
	// Requests are the pending requests of all children; Children are in a stable order, so a
	// request never reorders the cards.
	Requests []*requestView
	Children []childOverview
}

type childOverview struct {
	ID   int64
	Name string
	// Budget is today's shared budget with the added minutes, Left what remains of it.
	Used, Budget, Left int
	// State is one of the ring states; StateText says it in words, empty while all is well.
	State     string
	StateText string
	StateIcon string
	// RingFill is the length of the ring's arc out of its circumference, in SVG units.
	RingFill string
	// Overtime is what all the child's logins used today while not allowed to be used.
	Overtime int
	Grant    grantControls
	// OwnLogins are the logins with a budget of their own, which the shared numbers don't cover.
	OwnLogins []loginOverview
	// Reporting are the computers that reported a login of the child within loginIsOnWithin.
	Reporting []computerSeen
	// TestMode are the computers of the child that are in test mode, where nothing is locked.
	TestMode []string
	// Admins are the logins that can get around the limits.
	Admins []string
	// LastSeen says when a login of the child was last seen, if no computer reported just now.
	LastSeen string
	Linked   bool
}

type loginOverview struct {
	Computer           string
	UID                uint32
	Used, Budget, Left int
}

type computerSeen struct {
	Name, Ago string
}

// ringStateOf picks the colour of the ring: out while use is not allowed, a warning once the
// minutes left are at the first warning minute (the largest of them) or below.
func ringStateOf(allowed bool, minutesLeft int, warningMinutes []int) string {
	switch {
	case !allowed:
		return ringOut
	case len(warningMinutes) > 0 && minutesLeft <= slices.Max(warningMinutes):
		return ringWarning
	case minutesLeft <= 0:
		return ringWarning // unlocked by a grant that does not count, with nothing left of the budget
	}
	return ringOK
}

func stateText(state string, status rules.Status) string {
	switch {
	case state == ringOut && status.Reason == rules.ReasonBudgetUsedUp:
		return "No time left"
	case state == ringOut:
		return "Not allowed right now"
	case state == ringWarning && status.MinutesLeft <= 0:
		return "No budget left, unlocked for now"
	case state == ringWarning:
		return "Almost out of time"
	}
	return ""
}

// stateIcon is the icon of the state text: a blocked clock where the schedule is why use is not
// allowed.
func stateIcon(state string, status rules.Status) string {
	if state == ringOut && status.Reason != rules.ReasonBudgetUsedUp {
		return "blocked-clock"
	}
	return "warning"
}

// ringFill is how much of the ring's circumference shows the minutes left of the budget.
func ringFill(left, budget int) string {
	fraction := 0.0
	if budget > 0 {
		fraction = math.Min(1, math.Max(0, float64(left)/float64(budget)))
	}
	return fmt.Sprintf("%.1f", fraction*2*math.Pi*ringRadius)
}

// ago says how long ago in seconds below a minute, else in minutes.
func ago(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s ago", max(0, int(d/time.Second)))
	}
	return fmt.Sprintf("%d min ago", int(d/time.Minute))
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
		data.Children, data.Requests, err = w.childOverviews(tx, csrf)
		return err
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.render(rw, status, "overview", data)
}

// overviewFacts is what the overview of every child is made from, read once for all of them.
type overviewFacts struct {
	now           time.Time
	computerNames map[int64]string
	computers     map[int64]store.Computer
	logins        []store.Login
}

func (w *Web) overviewFactsOf(tx *store.Tx) (overviewFacts, error) {
	computers, err := tx.Computers()
	if err != nil {
		return overviewFacts{}, err
	}
	facts := overviewFacts{now: w.now(), computerNames: map[int64]string{}, computers: map[int64]store.Computer{}}
	for _, computer := range computers {
		facts.computerNames[computer.ID] = computer.Name
		facts.computers[computer.ID] = computer
	}
	facts.logins, err = tx.Logins()
	return facts, err
}

func (w *Web) childOverviews(tx *store.Tx, csrf string) ([]childOverview, []*requestView, error) {
	children, err := tx.Children()
	if err != nil {
		return nil, nil, err
	}
	facts, err := w.overviewFactsOf(tx)
	if err != nil {
		return nil, nil, err
	}
	var overviews []childOverview
	var requests []*requestView
	for _, child := range children {
		overview, err := w.overviewOf(tx, csrf, child, facts)
		if err != nil {
			return nil, nil, err
		}
		request, err := w.requestViewOf(tx, child, csrf)
		if err != nil {
			return nil, nil, err
		}
		if request != nil {
			requests = append(requests, request)
		}
		overviews = append(overviews, overview)
	}
	return overviews, requests, nil
}

// overviewOf is the state of one child today, as the overview card and the top of the child's
// profile show it.
func (w *Web) overviewOf(tx *store.Tx, csrf string, child store.Child, facts overviewFacts) (childOverview, error) {
	now := facts.now
	// A login-less "login" of the child is its shared budget.
	input, status, err := budgetStatus(tx, child, store.Login{ChildID: child.ID}, w.location, now)
	if err != nil {
		return childOverview{}, err
	}
	overtime, err := tx.OvertimeMinutes(child.ID, status.BudgetDay, status.BudgetDay)
	if err != nil {
		return childOverview{}, err
	}
	grant, err := w.grantControlsFor(tx, csrf, child, input, status, unlockMinutes)
	if err != nil {
		return childOverview{}, err
	}
	budget := input.Rules.BudgetMinutes[status.BudgetWeekday] + input.ExtraMinutes
	state := ringStateOf(status.Allowed, status.MinutesLeft, child.WarningMinutes)
	overview := childOverview{
		ID:        child.ID,
		Name:      child.Name,
		Used:      input.UsedMinutes,
		Budget:    budget,
		Left:      status.MinutesLeft,
		State:     state,
		StateText: stateText(state, status),
		StateIcon: stateIcon(state, status),
		RingFill:  ringFill(status.MinutesLeft, budget),
		// Absent from the map means none.
		Overtime: overtime[status.BudgetDay],
		Grant:    grant,
	}
	lastSeen := store.Login{}
	lastSeenComputer := ""
	reporting := map[string]time.Time{} // computer name to its latest report
	for _, login := range facts.logins {
		if login.ChildID != child.ID {
			continue
		}
		overview.Linked = true
		computer := facts.computerNames[login.ComputerID]
		if login.LastSeen.After(lastSeen.LastSeen) {
			lastSeen, lastSeenComputer = login, computer
		}
		if now.Sub(login.LastSeen) <= loginIsOnWithin && login.LastSeen.After(reporting[computer]) {
			reporting[computer] = login.LastSeen
		}
		if login.IsAdmin {
			overview.Admins = append(overview.Admins, fmt.Sprintf("%s (uid %d)", computer, login.UID))
		}
		if login.OwnBudget != nil {
			ownInput, ownStatus, err := budgetStatus(tx, child, login, w.location, now)
			if err != nil {
				return childOverview{}, err
			}
			overview.OwnLogins = append(overview.OwnLogins, loginOverview{
				Computer: computer,
				UID:      login.UID,
				Used:     ownInput.UsedMinutes,
				Budget:   ownInput.Rules.BudgetMinutes[ownStatus.BudgetWeekday],
				Left:     ownStatus.MinutesLeft,
			})
		}
	}
	overview.TestMode = testModeComputers(facts.logins, facts.computers, child.ID)
	for name, seen := range reporting {
		overview.Reporting = append(overview.Reporting, computerSeen{Name: name, Ago: ago(now.Sub(seen))})
	}
	slices.SortFunc(overview.Reporting, func(a, b computerSeen) int { return strings.Compare(a.Name, b.Name) })
	if len(reporting) == 0 && overview.Linked {
		overview.LastSeen = "No computer has reported yet"
		if !lastSeen.LastSeen.IsZero() {
			overview.LastSeen = fmt.Sprintf("Last seen %s on %s", w.formatSeen(lastSeen.LastSeen), lastSeenComputer)
		}
	}
	return overview, nil
}
