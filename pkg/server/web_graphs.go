package server

import (
	"html/template"
	"slices"
	"time"

	"github.com/gentoomaniac/screentime/pkg/server/charts"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// statsRange is a choice of the range switch on the child's page: so many budget days ending today.
type statsRange struct {
	Value string // in the URL
	Label string
	Days  int
}

var statsRanges = []statsRange{
	{"7d", "7 days", 7},
	{"30d", "30 days", 30},
	{"90d", "90 days", 90},
	{"1y", "1 year", 365},
}

const defaultStatsRange = "30d"

// statsRangeNamed finds the range by its URL value; the empty value is the default.
func statsRangeNamed(value string) (statsRange, bool) {
	if value == "" {
		value = defaultStatsRange
	}
	i := slices.IndexFunc(statsRanges, func(r statsRange) bool { return r.Value == value })
	if i < 0 {
		return statsRange{}, false
	}
	return statsRanges[i], true
}

// rangeLink is one link of the range switch.
type rangeLink struct {
	statsRange
	Current bool
}

// statsView is the Statistics section with the graphs, as HTML the charts package made.
type statsView struct {
	Ranges []rangeLink
	// Empty is true if nothing was recorded in the range.
	Empty                                  bool
	Daily, Heat, Weekly, Monthly, Requests template.HTML
}

// newStatsView reads the history of the range with a handful of queries and draws it. today is
// the child's current budget day, the last day of the range.
func (w *Web) newStatsView(tx *store.Tx, child store.Child, today time.Time, chosen statsRange) (*statsView, error) {
	view := &statsView{}
	for _, option := range statsRanges {
		view.Ranges = append(view.Ranges, rangeLink{option, option == chosen})
	}
	first := today.AddDate(0, 0, 1-chosen.Days)
	firstDay, lastDay := first.Format(time.DateOnly), today.Format(time.DateOnly)

	used, err := tx.UsedMinutesPerComputer(child.ID, firstDay, lastDay)
	if err != nil {
		return nil, err
	}
	budgets, err := tx.BudgetPerDay(child.ID, firstDay, lastDay)
	if err != nil {
		return nil, err
	}
	overtime, err := tx.OvertimeMinutes(child.ID, firstDay, lastDay)
	if err != nil {
		return nil, err
	}
	heat, err := tx.HourHeatmap(child.ID, firstDay, lastDay)
	if err != nil {
		return nil, err
	}
	requests, err := tx.RequestsPerWeek(child.ID, firstDay, lastDay, w.location)
	if err != nil {
		return nil, err
	}
	grants, err := tx.GrantedPerWeek(child.ID, firstDay, lastDay, w.location)
	if err != nil {
		return nil, err
	}
	weeks, err := store.WeeklyTotals(used, firstDay, lastDay)
	if err != nil {
		return nil, err
	}
	months, err := store.MonthlyTotals(used, firstDay, lastDay)
	if err != nil {
		return nil, err
	}

	view.Empty = len(used) == 0 && len(requests) == 0 && len(grants) == 0
	if view.Empty {
		return view, nil
	}
	view.Daily = template.HTML(charts.DailyUse(dailyUseOf(used, budgets, overtime)))
	view.Heat = template.HTML(charts.HeatMap(charts.Heat(heat)))
	view.Weekly = template.HTML(charts.Totals(totalsOf("week", weeks)))
	if len(months) > 1 {
		view.Monthly = template.HTML(charts.Totals(totalsOf("month", months)))
	}
	view.Requests = template.HTML(charts.Requests(requestsOf(requests, grants, first, today)))
	return view, nil
}

func dailyUseOf(used []store.ComputerDay, budgets []store.DayBudget, overtime map[string]int) charts.DailyUseData {
	var computers []string
	for _, row := range used {
		computers = append(computers, row.Computer)
	}
	slices.Sort(computers)
	data := charts.DailyUseData{Series: slices.Compact(computers)}

	byDay := make(map[string][]int)
	for _, row := range used {
		if byDay[row.BudgetDay] == nil {
			byDay[row.BudgetDay] = make([]int, len(data.Series))
		}
		byDay[row.BudgetDay][slices.Index(data.Series, row.Computer)] = row.Minutes
	}
	for _, budget := range budgets {
		minutes := byDay[budget.BudgetDay]
		if minutes == nil {
			minutes = make([]int, len(data.Series))
		}
		data.Days = append(data.Days, charts.Day{
			Date: budget.BudgetDay, Minutes: minutes, Budget: budget.Total(), Extra: budget.Extra, Overtime: overtime[budget.BudgetDay],
		})
	}
	return data
}

// totalsOf labels the weeks or months of the range; the first and last may only partly be in it.
func totalsOf(noun string, totals []store.PeriodTotal) charts.TotalsData {
	data := charts.TotalsData{Noun: noun}
	crossesYear := len(totals) > 0 && totals[0].Start[:4] != totals[len(totals)-1].Start[:4]
	for _, total := range totals {
		start, _ := time.Parse(time.DateOnly, total.Start)
		period := charts.Period{Days: total.Days, Minutes: total.Minutes}
		if noun == "week" {
			period.Label, period.Name, period.Partial = dateLabel(total.Start, crossesYear), "Week of "+total.Start, total.Days < 7
		} else {
			period.Label, period.Name = total.Start[:7], start.Format("January 2006") // months always have the year
			period.Partial = total.Days < int(start.AddDate(0, 1, 0).Sub(start)/(24*time.Hour))
		}
		data.Periods = append(data.Periods, period)
	}
	return data
}

// requestsOf lists every week of the range, also the ones without a request or grant.
func requestsOf(requests []store.WeekRequests, grants []store.WeekGrants, first, last time.Time) charts.RequestsData {
	requestsByWeek := map[string]store.WeekRequests{}
	for _, row := range requests {
		requestsByWeek[row.WeekStart] = row
	}
	grantsByWeek := map[string]store.WeekGrants{}
	for _, row := range grants {
		grantsByWeek[row.WeekStart] = row
	}
	var data charts.RequestsData
	crossesYear := first.Year() != last.Year()
	monday := first.AddDate(0, 0, -((int(first.Weekday()) + 6) % 7))
	for ; !monday.After(last); monday = monday.AddDate(0, 0, 7) {
		start := monday.Format(time.DateOnly)
		request, grant := requestsByWeek[start], grantsByWeek[start]
		data.Weeks = append(data.Weeks, charts.Week{
			Label: dateLabel(start, crossesYear), Name: "Week of " + start,
			Approved: request.Approved, Denied: request.Denied, Pending: request.Pending,
			CountingMinutes: grant.CountingMinutes, FreeMinutes: grant.NotCountingMinutes,
		})
	}
	return data
}

// dateLabel is a date for an axis: without the year unless the range crosses a new year.
func dateLabel(date string, withYear bool) string {
	if withYear {
		return date
	}
	return date[5:]
}
