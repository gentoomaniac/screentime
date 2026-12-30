package store

import (
	"fmt"
	"time"
)

// The queries here feed the statistics graphs (design/stats.md). Each takes the child and a range
// of budget days, firstBudgetDay to lastBudgetDay, both included. The last one is the child's
// current budget day: it keeps out what a client with a clock in the future reported. Rows are
// sparse, days or weeks without anything are absent, except where said.

// ComputerDay is the minutes used on one computer on one budget day.
type ComputerDay struct {
	BudgetDay string
	Computer  string
	Minutes   int
}

// UsedMinutesPerComputer is what all the child's logins used, per budget day and computer, by day
// and then computer name.
func (tx *Tx) UsedMinutesPerComputer(childID int64, firstBudgetDay, lastBudgetDay string) ([]ComputerDay, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT u.budget_day, c.name, SUM(u.minutes)
		FROM usage u JOIN logins l ON l.id = u.login_id JOIN computers c ON c.id = l.computer_id
		WHERE l.child_id = ? AND u.budget_day BETWEEN ? AND ?
		GROUP BY u.budget_day, c.id ORDER BY u.budget_day, c.name`,
		childID, firstBudgetDay, lastBudgetDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var days []ComputerDay
	for rows.Next() {
		var day ComputerDay
		if err := rows.Scan(&day.BudgetDay, &day.Computer, &day.Minutes); err != nil {
			return nil, err
		}
		days = append(days, day)
	}
	return days, rows.Err()
}

// DayBudget is the shared budget of one budget day.
type DayBudget struct {
	BudgetDay string
	// Base is the budget of the weekday the budget day starts on, by the child's rules as they
	// are now: past rule changes are not kept.
	Base int
	// Extra is what the parent added for that day.
	Extra int
}

// Total is the budget with the extra minutes.
func (b DayBudget) Total() int { return b.Base + b.Extra }

// BudgetPerDay is the child's shared budget for every budget day of the range, also the ones
// without use.
func (tx *Tx) BudgetPerDay(childID int64, firstBudgetDay, lastBudgetDay string) ([]DayBudget, error) {
	child, err := tx.ChildByID(childID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.tx.QueryContext(tx.ctx,
		"SELECT budget_day, minutes FROM extra_minutes WHERE child_id = ? AND budget_day BETWEEN ? AND ?",
		childID, firstBudgetDay, lastBudgetDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	extra := map[string]int{}
	for rows.Next() {
		var day string
		var minutes int
		if err := rows.Scan(&day, &minutes); err != nil {
			return nil, err
		}
		extra[day] = minutes
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var budgets []DayBudget
	err = eachBudgetDay(firstBudgetDay, lastBudgetDay, func(name string, day time.Time) {
		budgets = append(budgets, DayBudget{BudgetDay: name, Base: child.Rules.BudgetMinutes[day.Weekday()], Extra: extra[name]})
	})
	return budgets, err
}

// HourHeatmap is the use by weekday and hour of the day, for the time-of-day graph.
type HourHeatmap struct {
	// Minutes is summed over the range, by the weekday the budget day falls on (time.Weekday
	// counts Sunday as 0) and the wall-clock hour in the server's time zone. After a reset past
	// midnight an hour early in the budget day is on the next calendar day: it is counted with the
	// budget day's weekday all the same.
	Minutes [7][24]int
	// Days is how many budget days of the range fall on each weekday, those without use too:
	// Minutes divided by it is the average.
	Days [7]int
}

// HourHeatmap sums the child's hourly use over the range.
func (tx *Tx) HourHeatmap(childID int64, firstBudgetDay, lastBudgetDay string) (HourHeatmap, error) {
	var heatmap HourHeatmap
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT h.budget_day, h.hour, SUM(h.minutes)
		FROM hour_usage h JOIN logins l ON l.id = h.login_id
		WHERE l.child_id = ? AND h.budget_day BETWEEN ? AND ?
		GROUP BY h.budget_day, h.hour`,
		childID, firstBudgetDay, lastBudgetDay)
	if err != nil {
		return HourHeatmap{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var budgetDay string
		var hour, minutes int
		if err := rows.Scan(&budgetDay, &hour, &minutes); err != nil {
			return HourHeatmap{}, err
		}
		day, err := time.Parse(time.DateOnly, budgetDay)
		if err != nil {
			return HourHeatmap{}, fmt.Errorf("budget day %q: %w", budgetDay, err)
		}
		heatmap.Minutes[day.Weekday()][hour] += minutes
	}
	if err := rows.Err(); err != nil {
		return HourHeatmap{}, err
	}
	err = eachBudgetDay(firstBudgetDay, lastBudgetDay, func(_ string, day time.Time) { heatmap.Days[day.Weekday()]++ })
	return heatmap, err
}

// eachBudgetDay calls fn for every day from first to last, both included, in order.
func eachBudgetDay(first, last string, fn func(name string, day time.Time)) error {
	start, err := time.Parse(time.DateOnly, first)
	if err != nil {
		return fmt.Errorf("first budget day %q: %w", first, err)
	}
	end, err := time.Parse(time.DateOnly, last)
	if err != nil {
		return fmt.Errorf("last budget day %q: %w", last, err)
	}
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		fn(day.Format(time.DateOnly), day)
	}
	return nil
}

// PeriodTotal is the use of a week or a month.
type PeriodTotal struct {
	// Start is the first day of the period, "YYYY-MM-DD": the Monday of a week, the 1st of a month.
	Start string
	// Days is how many budget days of the range fall in the period, those without use too, so the
	// first and last period may be short: Minutes divided by it is the average per day.
	Days    int
	Minutes int
}

// WeeklyTotals adds up the use of days (as UsedMinutesPerComputer gives it) per week, Monday
// first, for the budget days first to last.
func WeeklyTotals(days []ComputerDay, firstBudgetDay, lastBudgetDay string) ([]PeriodTotal, error) {
	return periodTotals(days, firstBudgetDay, lastBudgetDay, func(day time.Time) time.Time {
		return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
	})
}

// MonthlyTotals is WeeklyTotals per calendar month.
func MonthlyTotals(days []ComputerDay, firstBudgetDay, lastBudgetDay string) ([]PeriodTotal, error) {
	return periodTotals(days, firstBudgetDay, lastBudgetDay, func(day time.Time) time.Time {
		return time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	})
}

func periodTotals(used []ComputerDay, firstBudgetDay, lastBudgetDay string, startOf func(time.Time) time.Time) ([]PeriodTotal, error) {
	minutes := map[string]int{}
	for _, day := range used {
		minutes[day.BudgetDay] += day.Minutes
	}
	var totals []PeriodTotal
	err := eachBudgetDay(firstBudgetDay, lastBudgetDay, func(name string, day time.Time) {
		start := startOf(day).Format(time.DateOnly)
		if len(totals) == 0 || totals[len(totals)-1].Start != start {
			totals = append(totals, PeriodTotal{Start: start})
		}
		totals[len(totals)-1].Days++
		totals[len(totals)-1].Minutes += minutes[name]
	})
	return totals, err
}

// WeekRequests counts the requests the child made in a week, by what became of them.
type WeekRequests struct {
	// WeekStart is the Monday of the week, "YYYY-MM-DD".
	WeekStart              string
	Made, Approved, Denied int
	Pending                int
}

// RequestsPerWeek counts the child's requests by the week they were made in, in location, for the
// weeks the range touches that have any, oldest first.
func (tx *Tx) RequestsPerWeek(childID int64, firstBudgetDay, lastBudgetDay string, location *time.Location) ([]WeekRequests, error) {
	from, to, err := rangeTimes(firstBudgetDay, lastBudgetDay, location)
	if err != nil {
		return nil, err
	}
	rows, err := tx.tx.QueryContext(tx.ctx,
		"SELECT made, state FROM requests WHERE child_id = ? AND made >= ? AND made < ? ORDER BY made",
		childID, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var weeks []WeekRequests
	for rows.Next() {
		var made int64
		var state RequestState
		if err := rows.Scan(&made, &state); err != nil {
			return nil, err
		}
		start := weekStart(time.UnixMilli(made), location)
		if len(weeks) == 0 || weeks[len(weeks)-1].WeekStart != start {
			weeks = append(weeks, WeekRequests{WeekStart: start})
		}
		week := &weeks[len(weeks)-1]
		week.Made++
		switch state {
		case RequestApproved:
			week.Approved++
		case RequestDenied:
			week.Denied++
		default:
			week.Pending++
		}
	}
	return weeks, rows.Err()
}

// WeekGrants is the time the parent granted in a week.
type WeekGrants struct {
	// WeekStart is the Monday of the week, "YYYY-MM-DD".
	WeekStart string
	// CountingMinutes is the time of grants whose use counted toward the limit, NotCountingMinutes
	// of the others. A grant counts for the week it began in, for as long as it ran: one ended
	// early only for that long. Whole minutes, rounded down once per week.
	CountingMinutes, NotCountingMinutes int
}

// GrantedPerWeek adds up the grants the child got, by the week they began in, in location, for
// the weeks the range touches that have any, oldest first.
func (tx *Tx) GrantedPerWeek(childID int64, firstBudgetDay, lastBudgetDay string, location *time.Location) ([]WeekGrants, error) {
	from, to, err := rangeTimes(firstBudgetDay, lastBudgetDay, location)
	if err != nil {
		return nil, err
	}
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT from_at, MIN(until, COALESCE(ended, until)), counts FROM grant_history
		WHERE child_id = ? AND from_at >= ? AND from_at < ? ORDER BY from_at, id`,
		childID, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type seconds struct{ counting, notCounting int64 }
	var weeks []WeekGrants
	var inWeek []seconds
	for rows.Next() {
		var fromAt, endedAt int64
		var counts bool
		if err := rows.Scan(&fromAt, &endedAt, &counts); err != nil {
			return nil, err
		}
		start := weekStart(time.Unix(fromAt, 0), location)
		if len(weeks) == 0 || weeks[len(weeks)-1].WeekStart != start {
			weeks = append(weeks, WeekGrants{WeekStart: start})
			inWeek = append(inWeek, seconds{})
		}
		if counts {
			inWeek[len(inWeek)-1].counting += endedAt - fromAt
		} else {
			inWeek[len(inWeek)-1].notCounting += endedAt - fromAt
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range weeks {
		weeks[i].CountingMinutes = int(inWeek[i].counting / 60)
		weeks[i].NotCountingMinutes = int(inWeek[i].notCounting / 60)
	}
	return weeks, nil
}

// rangeTimes is the span from the start of the first budget day's calendar date to the end of the
// last one's, in location: when requests and grants of the range happened.
func rangeTimes(firstBudgetDay, lastBudgetDay string, location *time.Location) (from, to time.Time, err error) {
	first, err := time.ParseInLocation(time.DateOnly, firstBudgetDay, location)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("first budget day %q: %w", firstBudgetDay, err)
	}
	last, err := time.ParseInLocation(time.DateOnly, lastBudgetDay, location)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("last budget day %q: %w", lastBudgetDay, err)
	}
	return first, last.AddDate(0, 0, 1), nil
}

// weekStart is the Monday of the week t falls in, in location, as "YYYY-MM-DD".
func weekStart(t time.Time, location *time.Location) string {
	local := t.In(location)
	return local.AddDate(0, 0, -((int(local.Weekday()) + 6) % 7)).Format(time.DateOnly)
}
