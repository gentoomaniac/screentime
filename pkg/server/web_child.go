package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

const minutesPerDay = 24 * 60

// weekdayOrder is the order the pages list the days in, Monday first.
var weekdayOrder = []time.Weekday{
	time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday,
}

// The tabs of the child's profile. Statistics is the profile's own address, Rules adds its name.
const (
	tabStatistics = "statistics"
	tabRules      = "rules"
)

// childTabPath is the address of a tab of the child's profile.
func childTabPath(id int64, tab string) string {
	if tab == tabStatistics {
		return fmt.Sprintf("/children/%d", id)
	}
	return fmt.Sprintf("/children/%d/%s", id, tab)
}

type childPage struct {
	page
	// Tab is the tab shown: statistics or rules.
	Tab string
	// Zone is the server's time zone, which every time of the rules is in.
	Zone      string
	ID        int64
	Name      string
	BudgetDay string
	// Overview is the state of the child today, which every tab shows above its content.
	Overview childOverview
	// Overtime lists the days of the last week with use after the time was up, newest first.
	Overtime []overtimeDay
	// Statistics is whether history is kept for this child.
	Statistics bool
	// Graphs is the drawn history, only set where the page shows it.
	Graphs *statsView
	// Request is the child's pending request for more time, nil if none.
	Request *requestView
	Form    childForm
	Errors  []string
	// Done is what a change did, set by the change itself for the snackbar after the redirect.
	Done string
}

type overtimeDay struct {
	BudgetDay string
	Minutes   int
}

// overtimeDaysShown is how many budget days, the current one included, the child page looks back.
const overtimeDaysShown = 7

// childForm holds the text of the edit form, as shown and as typed, so a form with mistakes comes
// back with what was typed.
type childForm struct {
	Reset, Warning, Grace string
	LogoutAfterGrace      bool
	Days                  []dayForm
	// Version identifies the stored rules this form started from, see formOfChild.
	Version string
	// The problems of the fields, for the page to show beside them; empty if the field is fine.
	ResetProblem, WarningProblem, GraceProblem string
}

// The choices for when a day's allowed windows apply: all day, or only the windows listed.
const (
	allowedAllDay  = "all"
	allowedWindows = "selected"
)

type dayForm struct {
	Index  int // the weekday as time.Weekday counts it
	Name   string
	Budget string
	// AllowedMode is allowedAllDay or allowedWindows; Allowed holds the windows of the second.
	AllowedMode string
	Allowed     []windowForm
	Denied      []windowForm
	// Problem says that the day has a mistake, for the editor to open it; the others say which.
	Problem                                      bool
	BudgetProblem, AllowedProblem, DeniedProblem string
}

// windowForm is a window as typed: the clock times of its start and end.
type windowForm struct{ Start, End string }

// formOfChild is the rules form for the child as stored. Its Version changes whenever the stored
// rules do, so that a save from a page loaded before someone else's save can be told apart and
// refused: two parents editing the same rules must not silently overwrite each other.
func formOfChild(child store.Child) childForm {
	form := childForm{
		Reset:            formatClock(child.Rules.ResetMinute),
		Warning:          joinInts(child.WarningMinutes),
		Grace:            strconv.Itoa(child.GraceMinutes),
		LogoutAfterGrace: child.LogoutAfterGrace,
	}
	for _, weekday := range weekdayOrder {
		day := dayForm{
			Index:       int(weekday),
			Name:        weekday.String(),
			Budget:      strconv.Itoa(child.Rules.BudgetMinutes[weekday]),
			AllowedMode: allowedAllDay,
			Allowed:     windowFormsOf(child.Rules.Allowed[weekday]),
			Denied:      windowFormsOf(child.Rules.Denied[weekday]),
		}
		if len(day.Allowed) > 0 {
			day.AllowedMode = allowedWindows
		}
		form.Days = append(form.Days, day)
	}
	// The version covers everything the form shows, so it is made before it is set.
	sum := sha256.Sum256(fmt.Appendf(nil, "%#v", form))
	form.Version = hex.EncodeToString(sum[:8])
	return form
}

func windowFormsOf(windows []rules.Window) []windowForm {
	forms := make([]windowForm, len(windows))
	for i, window := range windows {
		forms[i] = windowForm{Start: formatClock(window.Start), End: formatClock(window.End)}
	}
	return forms
}

func joinInts(numbers []int) string {
	parts := make([]string, len(numbers))
	for i, n := range numbers {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

// parseMinutes reads a whole number of minutes from 0 to max.
func parseMinutes(text string, max int) (int, error) {
	minutes, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || minutes < 0 || minutes > max {
		return 0, fmt.Errorf("%q is not a whole number of minutes from 0 to %d", strings.TrimSpace(text), max)
	}
	return minutes, nil
}

// applyForm reads the posted edit form into the child. It returns the form as typed and a
// message for everything wrong with it; the child is only complete if there are none.
func applyForm(r *http.Request, child *store.Child) (childForm, []string) {
	form := childForm{
		Reset:            r.PostFormValue("reset"),
		Warning:          r.PostFormValue("warning"),
		Grace:            r.PostFormValue("grace"),
		LogoutAfterGrace: r.PostFormValue("logout") != "",
	}
	var problems []string
	// complain lists a mistake and keeps its text for the field it is about.
	complain := func(field *string, what string, err error) {
		*field = err.Error()
		problems = append(problems, what+": "+err.Error())
	}

	if minute, err := parseClock(form.Reset); err != nil {
		complain(&form.ResetProblem, "Reset time", err)
	} else if minute == minutesPerDay {
		complain(&form.ResetProblem, "Reset time", fmt.Errorf("%q is not before 24:00", strings.TrimSpace(form.Reset)))
	} else {
		child.Rules.ResetMinute = minute
	}

	child.WarningMinutes = nil
	for _, part := range strings.Split(form.Warning, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		if minutes, err := parseMinutes(part, minutesPerDay); err != nil {
			complain(&form.WarningProblem, "Warning minutes", err)
		} else {
			child.WarningMinutes = append(child.WarningMinutes, minutes)
		}
	}
	if minutes, err := parseMinutes(form.Grace, minutesPerDay); err != nil {
		complain(&form.GraceProblem, "Grace minutes", err)
	} else {
		child.GraceMinutes = minutes
	}
	child.LogoutAfterGrace = form.LogoutAfterGrace

	for _, weekday := range weekdayOrder {
		// The windows are rows of two fields, posted as two lists of the same length.
		day := dayForm{
			Index:       int(weekday),
			Name:        weekday.String(),
			Budget:      r.PostFormValue(fmt.Sprintf("budget-%d", weekday)),
			AllowedMode: r.PostFormValue(fmt.Sprintf("allowed-mode-%d", weekday)),
			Allowed:     zipWindowForms(r.PostForm[fmt.Sprintf("allowed-start-%d", weekday)], r.PostForm[fmt.Sprintf("allowed-end-%d", weekday)]),
			Denied:      zipWindowForms(r.PostForm[fmt.Sprintf("denied-start-%d", weekday)], r.PostForm[fmt.Sprintf("denied-end-%d", weekday)]),
		}
		problemsBefore := len(problems)

		if minutes, err := parseMinutes(day.Budget, minutesPerDay); err != nil {
			complain(&day.BudgetProblem, day.Name+" budget", err)
		} else {
			child.Rules.BudgetMinutes[weekday] = minutes
		}
		switch day.AllowedMode {
		case allowedAllDay:
			child.Rules.Allowed[weekday] = nil
		case allowedWindows:
			if windows, err := parseWindows(day.Allowed); err != nil {
				complain(&day.AllowedProblem, day.Name+" allowed", err)
			} else if len(windows) == 0 {
				complain(&day.AllowedProblem, day.Name+" allowed", errors.New("Selected windows needs at least one window; choose All day to allow the whole day"))
			} else {
				child.Rules.Allowed[weekday] = windows
			}
		default:
			complain(&day.AllowedProblem, day.Name+" allowed", errors.New("choose All day or Selected windows"))
		}
		if windows, err := parseWindows(day.Denied); err != nil {
			complain(&day.DeniedProblem, day.Name+" denied", err)
		} else {
			child.Rules.Denied[weekday] = windows
		}
		day.Problem = len(problems) > problemsBefore
		form.Days = append(form.Days, day)
	}
	return form, problems
}

func (w *Web) newChildPage(tx *store.Tx, r *http.Request, child store.Child, csrf, tab string) (childPage, error) {
	facts, err := w.overviewFactsOf(tx)
	if err != nil {
		return childPage{}, err
	}
	overview, err := w.overviewOf(tx, csrf, child, facts)
	if err != nil {
		return childPage{}, err
	}
	_, status, err := budgetStatus(tx, child, store.Login{ChildID: child.ID}, w.location, facts.now)
	if err != nil {
		return childPage{}, err
	}
	today, err := time.Parse(time.DateOnly, status.BudgetDay)
	if err != nil {
		return childPage{}, err
	}
	overtime, err := tx.OvertimeMinutes(child.ID, today.AddDate(0, 0, 1-overtimeDaysShown).Format(time.DateOnly), status.BudgetDay)
	if err != nil {
		return childPage{}, err
	}
	var overtimeDays []overtimeDay
	for _, day := range slices.Backward(slices.Sorted(maps.Keys(overtime))) {
		overtimeDays = append(overtimeDays, overtimeDay{BudgetDay: day, Minutes: overtime[day]})
	}
	request, err := w.requestViewOf(tx, child, csrf)
	if err != nil {
		return childPage{}, err
	}
	data := childPage{
		page:       w.loggedInPage(r, "overview", child.Name, csrf),
		Tab:        tab,
		Zone:       w.location.String(),
		ID:         child.ID,
		Name:       child.Name,
		BudgetDay:  status.BudgetDay,
		Overview:   overview,
		Overtime:   overtimeDays,
		Statistics: child.Statistics,
		Request:    request,
		Form:       formOfChild(child),
	}
	return data, nil
}

// drawGraphs adds the history of the chosen range to the page, if its tab shows it. It is left to
// the pages that are rendered: a change that redirects never needs the graphs.
func (w *Web) drawGraphs(tx *store.Tx, child store.Child, data *childPage, chosen statsRange) error {
	if data.Tab != tabStatistics || !child.Statistics {
		return nil
	}
	today, err := time.Parse(time.DateOnly, data.BudgetDay)
	if err != nil {
		return err
	}
	data.Graphs, err = w.newStatsView(tx, child, today, chosen)
	return err
}

// redirectToProfile sends the old address of the statistics to the profile, which shows them now.
func redirectToProfile(rw http.ResponseWriter, r *http.Request, _ string) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	target := childTabPath(id, tabStatistics)
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(rw, r, target, http.StatusSeeOther)
}

// showChildTab shows one tab of the child's profile. A push notification leads to the review of a
// request at the profile's own address.
func (w *Web) showChildTab(tab string) func(rw http.ResponseWriter, r *http.Request, csrf string) {
	return func(rw http.ResponseWriter, r *http.Request, csrf string) {
		id, ok := pathID(rw, r)
		if !ok {
			return
		}
		if requestID := r.URL.Query().Get("approve"); tab == tabStatistics && requestID != "" {
			w.showReview(rw, r, csrf, id, requestID)
			return
		}
		chosen, ok := statsRangeNamed(r.URL.Query().Get("range"))
		if !ok {
			http.Error(rw, "unknown range, want 7d, 30d, 90d or 1y", http.StatusBadRequest)
			return
		}
		var data childPage
		err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
			child, err := tx.ChildByID(id)
			if err != nil {
				return err
			}
			if data, err = w.newChildPage(tx, r, child, csrf, tab); err != nil {
				return err
			}
			return w.drawGraphs(tx, child, &data, chosen)
		})
		if err != nil {
			w.fail(rw, r, err)
			return
		}
		w.render(rw, http.StatusOK, "child", data)
	}
}

// changeChild runs change on the child in a transaction. If change returns problems it must not
// have stored anything; the tab of the child page is shown again with them, and with the form as
// change left it in data. Otherwise change says in data.Done what it did, and the tab is loaded again.
func (w *Web) changeChild(rw http.ResponseWriter, r *http.Request, csrf, tab string, change func(tx *store.Tx, child *store.Child, data *childPage) (problems []string, err error)) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	var data childPage
	var problems []string
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		child, err := tx.ChildByID(id)
		if err != nil {
			return err
		}
		if data, err = w.newChildPage(tx, r, child, csrf, tab); err != nil {
			return err
		}
		if problems, err = change(tx, &child, &data); err != nil || len(problems) == 0 {
			return err
		}
		chosen, _ := statsRangeNamed("")
		return w.drawGraphs(tx, child, &data, chosen)
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	if len(problems) > 0 {
		data.Errors = problems
		w.render(rw, http.StatusBadRequest, "child", data)
		return
	}
	w.redirectWithFlash(rw, r, childTabPath(id, tab), data.Done)
}

func (w *Web) editChild(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.changeChild(rw, r, csrf, tabRules, func(tx *store.Tx, child *store.Child, data *childPage) ([]string, error) {
		stored := formOfChild(*child).Version
		form, problems := applyForm(r, child)
		form.Version = stored // a refused form is saved against what is stored now, once it is checked
		data.Form = form
		if r.PostFormValue("version") != stored {
			return []string{fmt.Sprintf("Someone else changed %s's rules meanwhile; your changes are shown, check and save again", child.Name)}, nil
		}
		if len(problems) > 0 {
			return problems, nil
		}
		if err := tx.UpdateChild(*child); err != nil {
			return []string{err.Error()}, nil // rules the form checks less strictly than the store
		}
		data.Done = fmt.Sprintf("Saved %s's rules", child.Name)
		return nil, nil
	})
}

func (w *Web) addMinutes(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.changeChild(rw, r, csrf, tabStatistics, func(tx *store.Tx, child *store.Child, data *childPage) ([]string, error) {
		minutes, err := parseMinutes(r.PostFormValue("minutes"), minutesPerDay)
		if err != nil || minutes == 0 {
			return []string{"Add minutes: want a whole number of minutes from 1 to " + strconv.Itoa(minutesPerDay)}, nil
		}
		_, status, err := budgetStatus(tx, *child, store.Login{ChildID: child.ID}, w.location, w.now())
		if err != nil {
			return nil, err
		}
		data.Done = fmt.Sprintf("Added %d minutes to %s's shared time for this budget day", minutes, child.Name)
		return nil, tx.AddExtraMinutes(child.ID, status.BudgetDay, minutes)
	})
}

// grantControls is what the overview and the child page need to show and change a child's grant,
// and to fill the form that sets a new one.
type grantControls struct {
	CSRF      string
	ChildID   int64
	ChildName string
	// Until is when the active grant ends, empty if there is none; Counts says whether its time
	// counts toward the limit.
	Until  string
	Counts bool
	// Spans are the lengths the form offers, each with the time it would end now; ChosenEnd is the
	// end of the one chosen.
	Spans     []spanChoice
	ChosenEnd string
	// BudgetUsedUp says that every budget that applies to the child's logins is empty, so a grant
	// that counts adds no time.
	BudgetUsedUp bool
}

// spanChoice is a length of a grant the form offers, as the form posts it and as the page says it.
type spanChoice struct {
	Value, Label string
	// End is when a grant of this length, set now, would end.
	End    string
	Chosen bool
}

// untilText says when a grant ends: the time of day, with the weekday if it is not today.
func (w *Web) untilText(until, now time.Time) string {
	until, now = until.In(w.location), now.In(w.location)
	if until.YearDay() == now.YearDay() && until.Year() == now.Year() {
		return until.Format("15:04")
	}
	return until.Format("Mon 15:04")
}

func countingText(counts bool) string {
	if counts {
		return "counts toward the limit"
	}
	return "doesn't count toward the limit"
}

// restOfDayEnd is when the budget day budgetDay ends: the child's next reset.
func (w *Web) restOfDayEnd(child store.Child, budgetDay string) (time.Time, error) {
	day, err := time.ParseInLocation(time.DateOnly, budgetDay, w.location)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(day.Year(), day.Month(), day.Day()+1, 0, child.Rules.ResetMinute, 0, 0, w.location), nil
}

// grantControlsFor makes the grant controls of the child. The form offers the six spans, with the
// one of chosenMinutes chosen (0 is the rest of the day).
func (w *Web) grantControlsFor(tx *store.Tx, csrf string, child store.Child, input rules.Input, status rules.Status, chosenMinutes int) (grantControls, error) {
	now := w.now()
	controls := grantControls{CSRF: csrf, ChildID: child.ID, ChildName: child.Name}
	if status.GrantActive {
		controls.Until = w.untilText(input.Grant.Until, now)
		controls.Counts = input.Grant.Counts
	}
	for _, minutes := range requestSpans {
		until := now.Add(time.Duration(minutes) * time.Minute)
		if minutes == 0 {
			var err error
			if until, err = w.restOfDayEnd(child, status.BudgetDay); err != nil {
				return grantControls{}, err
			}
		}
		choice := spanChoice{Value: spanValue(minutes), Label: spanButtonLabel(minutes), End: w.untilText(until, now), Chosen: minutes == chosenMinutes}
		controls.Spans = append(controls.Spans, choice)
		if choice.Chosen {
			controls.ChosenEnd = choice.End
		}
	}
	var err error
	controls.BudgetUsedUp, err = w.budgetsUsedUp(tx, child, status)
	return controls, err
}

// budgetsUsedUp says whether the shared budget and the own budget of every login are empty.
func (w *Web) budgetsUsedUp(tx *store.Tx, child store.Child, shared rules.Status) (bool, error) {
	if shared.MinutesLeft > 0 {
		return false, nil
	}
	logins, err := tx.Logins()
	if err != nil {
		return false, err
	}
	for _, login := range logins {
		if login.ChildID != child.ID || login.OwnBudget == nil {
			continue
		}
		_, status, err := budgetStatus(tx, child, login, w.location, w.now())
		if err != nil {
			return false, err
		}
		if status.MinutesLeft > 0 {
			return false, nil
		}
	}
	return true, nil
}

// unlockMinutes is the span the Unlock dialog starts with.
const unlockMinutes = 60

// grantSpans are the lengths the page offers, by the value its buttons post. The other one,
// "day", lasts until the end of the budget day.
var grantSpans = map[string]time.Duration{"15": 15 * time.Minute, "30": 30 * time.Minute, "60": time.Hour, "120": 2 * time.Hour, "180": 3 * time.Hour}

func (w *Web) grantChild(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.changeChild(rw, r, csrf, tabStatistics, func(tx *store.Tx, child *store.Child, data *childPage) ([]string, error) {
		now := w.now()
		grant := rules.Grant{Counts: r.PostFormValue("counts") != ""}
		span := r.PostFormValue("span")
		grantedMinutes := 0 // the rest of the day
		if length, ok := grantSpans[span]; ok {
			grant.Until = now.Add(length)
			grantedMinutes = int(length / time.Minute)
		} else if span == "day" {
			_, status, err := budgetStatus(tx, *child, store.Login{ChildID: child.ID}, w.location, now)
			if err != nil {
				return nil, err
			}
			if grant.Until, err = w.restOfDayEnd(*child, status.BudgetDay); err != nil {
				return nil, err
			}
		} else {
			return []string{"Unlock: choose 15 min, 30 min, 1 hour, 2 hours, 3 hours or the rest of the day"}, nil
		}
		// Approving a request: the grant answers it, so a request that is gone changes nothing.
		id := r.PostFormValue("request")
		data.Done = fmt.Sprintf("Unlocked %s until %s (%s)", child.Name, w.untilText(grant.Until, now), countingText(grant.Counts))
		if id != "" {
			approved, err := tx.AnswerRequest(child.ID, id, store.RequestApproved, grantedMinutes, now)
			if err != nil {
				return nil, err
			}
			if !approved {
				return []string{requestChanged + "nothing was approved."}, nil
			}
			data.Done = fmt.Sprintf("Approved %s's request: unlocked until %s (%s)", child.Name, w.untilText(grant.Until, now), countingText(grant.Counts))
		}
		return nil, tx.SetGrant(child.ID, grant, now, id)
	})
}

func (w *Web) endGrant(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.changeChild(rw, r, csrf, tabStatistics, func(tx *store.Tx, child *store.Child, data *childPage) ([]string, error) {
		data.Done = fmt.Sprintf("Ended %s's unlock", child.Name)
		return nil, tx.EndGrant(child.ID, w.now())
	})
}

// setStatistics turns the child's statistics on or off. Turning them off deletes the older history
// at once; the page asks first.
func (w *Web) setStatistics(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.changeChild(rw, r, csrf, tabStatistics, func(tx *store.Tx, child *store.Child, data *childPage) ([]string, error) {
		choice := r.PostFormValue("statistics")
		if choice != "on" && choice != "off" {
			return []string{"Statistics: choose on or off"}, nil
		}
		if err := tx.SetStatistics(child.ID, choice == "on"); err != nil {
			return nil, err
		}
		if choice == "on" {
			data.Done = fmt.Sprintf("Turned statistics on for %s", child.Name)
			return nil, nil
		}
		data.Done = fmt.Sprintf("Turned statistics off for %s and deleted their older history", child.Name)
		return nil, dropHistoryBeyondEnforcement(tx, *child, w.location, w.now())
	})
}

func (w *Web) commandChild(rw http.ResponseWriter, r *http.Request, csrf string) {
	commands := map[string]screentimev1.Command{
		"lock":   screentimev1.Command_COMMAND_LOCK_NOW,
		"logout": screentimev1.Command_COMMAND_LOG_OUT_NOW,
	}
	name := r.PostFormValue("command")
	command, ok := commands[name]
	if !ok {
		http.Error(rw, "unknown command", http.StatusBadRequest)
		return
	}
	w.changeChild(rw, r, csrf, tabStatistics, func(tx *store.Tx, child *store.Child, data *childPage) ([]string, error) {
		// Never "locked": a command only reaches the computer when it next checks in.
		data.Done = fmt.Sprintf("%s queued for %s; delivered when the computer next checks in", strings.ToUpper(name[:1])+name[1:], child.Name)
		return nil, tx.AddCommand(child.ID, command)
	})
}

func (w *Web) addChild(rw http.ResponseWriter, r *http.Request, csrf string) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	var id int64
	var problem string
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		if name == "" {
			problem = "Give the child a name."
			return nil
		}
		children, err := tx.Children()
		if err != nil {
			return err
		}
		for _, existing := range children {
			if existing.Name == name {
				problem = fmt.Sprintf("There is a child called %q already.", name)
				return nil
			}
		}
		child, err := tx.AddChild(name)
		id = child.ID
		return err
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	if problem != "" {
		w.showOverview(rw, r, csrf, http.StatusBadRequest, problem)
		return
	}
	w.redirectWithFlash(rw, r, fmt.Sprintf("/children/%d", id), "Added "+name)
}
