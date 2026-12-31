package server

import (
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gentoomaniac/screentime/pkg/server/charts"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// How many budget days, the current one included, the "last 7 days" and "last 30 days" columns and
// the graph cover.
const (
	weekDays  = 7
	monthDays = 30
)

type computerPage struct {
	page
	ID   int64
	Name string
	// Mode is what the computer does, and what the parents asked for.
	Mode modeView
	// Activity is what the client did or would have done in the last days, newest first.
	Activity []activityRow
	// Facts are what the computer is, in the order shown.
	Facts []fact
	// NotReported says why there is no system information; empty if there is.
	NotReported string
	Children    []childUse
}

type fact struct{ Label, Value string }

// childUse is what one child used on the computer, in minutes.
type childUse struct {
	Name               string
	Today, Week, Month int
	StatisticsOff      bool
	Graph              template.HTML
}

// lastReportText says how long ago the computer polled, in the largest sensible unit.
func lastReportText(since time.Duration) string {
	switch {
	case since < time.Hour:
		return ago(since)
	case since < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(since/time.Hour))
	}
	return fmt.Sprintf("%d days ago", int(since/(24*time.Hour)))
}

// summaryOf is the line under a computer's name on the Computers page.
func (w *Web) summaryOf(computer store.Computer) string {
	if computer.LastPoll.IsZero() {
		return "Not reported yet"
	}
	report := "last report " + lastReportText(w.now().Sub(computer.LastPoll))
	if computer.System.OSName == "" {
		return report
	}
	return computer.System.OSName + " · " + report
}

// factsOf lists what the page says about the computer. What the client could not read shows as
// "Unknown".
func (w *Web) factsOf(computer store.Computer) []fact {
	facts := []fact{{"Name", computer.Name}}
	if info := computer.System; info.Reported() {
		orUnknown := func(text string) string {
			if text == "" {
				return "Unknown"
			}
			return text
		}
		cpu := orUnknown(info.CPUModel)
		if info.CPUModel != "" && info.CPUCores > 0 {
			cpu = fmt.Sprintf("%s, %d threads", info.CPUModel, info.CPUCores)
		}
		memory, upSince := "Unknown", "Unknown"
		if info.MemoryBytes > 0 {
			// The kernel's MemTotal counts in 1024s and is a little below what the machine is sold as,
			// so whole GB of it match the size people know.
			memory = fmt.Sprintf("%.0f GB", float64(info.MemoryBytes)/(1<<30))
		}
		if info.BootTime > 0 {
			upSince = time.Unix(info.BootTime, 0).In(w.location).Format("Mon 2 Jan 15:04")
		}
		facts = append(facts,
			fact{"Host name", orUnknown(info.Hostname)},
			fact{"OS", orUnknown(info.OSName)},
			fact{"Kernel", orUnknown(info.Kernel)},
			fact{"Architecture", orUnknown(info.Architecture)},
			fact{"CPU", cpu},
			fact{"Memory", memory},
			fact{"Up since", upSince},
			fact{"Client version", info.ClientVersion},
		)
	}
	lastReport := "Never"
	if !computer.LastPoll.IsZero() {
		lastReport = lastReportText(w.now().Sub(computer.LastPoll))
	}
	return append(facts, fact{"Last report", lastReport})
}

// usageTotals sums the minutes of rows for the budget day today, the last 7 days and all of rows
// (the last 30 days), today included.
func usageTotals(rows []store.ComputerDay, today time.Time) (day, week, month int) {
	todayName := today.Format(time.DateOnly)
	weekStart := today.AddDate(0, 0, 1-weekDays).Format(time.DateOnly)
	for _, row := range rows {
		month += row.Minutes
		if row.BudgetDay >= weekStart {
			week += row.Minutes
		}
		if row.BudgetDay == todayName {
			day += row.Minutes
		}
	}
	return day, week, month
}

func (w *Web) showComputer(rw http.ResponseWriter, r *http.Request, csrf string) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	var data computerPage
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		computer, err := tx.ComputerByID(id)
		if err != nil {
			return err
		}
		data = computerPage{
			page: w.loggedInPage(r, "computers", computer.Name, csrf), ID: computer.ID, Name: computer.Name,
			Mode: describeMode(computer), Facts: w.factsOf(computer),
		}
		if data.Activity, err = w.activityOf(tx, computer); err != nil {
			return err
		}
		switch {
		case computer.System.Reported():
		case computer.LastPoll.IsZero():
			data.NotReported = "Not reported yet: the client has not polled this server."
		default:
			data.NotReported = "The client is older than this server: it polls but does not tell what the computer is."
		}
		data.Children, err = w.childrenOnComputer(tx, computer)
		return err
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.render(rw, http.StatusOK, "computer", data)
}

// childrenOnComputer tells for each child with a login on the computer how much it was used, by
// name. The daily graph shows this computer's use against the child's shared budget, which is for
// all their computers.
func (w *Web) childrenOnComputer(tx *store.Tx, computer store.Computer) ([]childUse, error) {
	logins, err := tx.LoginsOfComputer(computer.ID)
	if err != nil {
		return nil, err
	}
	var uses []childUse
	seen := map[int64]bool{}
	for _, login := range logins {
		if seen[login.ChildID] {
			continue
		}
		seen[login.ChildID] = true
		child, err := tx.ChildByID(login.ChildID)
		if err != nil {
			return nil, err
		}
		_, status, err := budgetStatus(tx, child, store.Login{ChildID: child.ID}, w.location, w.now())
		if err != nil {
			return nil, err
		}
		today, err := time.Parse(time.DateOnly, status.BudgetDay)
		if err != nil {
			return nil, err
		}
		first := today.AddDate(0, 0, 1-monthDays).Format(time.DateOnly)
		all, err := tx.UsedMinutesPerComputer(child.ID, first, status.BudgetDay)
		if err != nil {
			return nil, err
		}
		here := slices.DeleteFunc(all, func(row store.ComputerDay) bool { return row.Computer != computer.Name })
		budgets, err := tx.BudgetPerDay(child.ID, first, status.BudgetDay)
		if err != nil {
			return nil, err
		}
		use := childUse{Name: child.Name, StatisticsOff: !child.Statistics}
		use.Today, use.Week, use.Month = usageTotals(here, today)
		use.Graph = template.HTML(charts.DailyUse(dailyUseOf(here, budgets, nil)))
		uses = append(uses, use)
	}
	slices.SortFunc(uses, func(a, b childUse) int { return strings.Compare(a.Name, b.Name) })
	return uses, nil
}
