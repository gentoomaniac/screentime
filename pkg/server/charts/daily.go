package charts

import (
	"fmt"
	"strings"
)

// Day is one budget day of the daily graph.
type Day struct {
	Date string // YYYY-MM-DD
	// Minutes is the use per series, in the order of DailyUseData.Series.
	Minutes []int
	// Budget is the day's shared budget with the extra minutes, Extra the extra part of it.
	Budget, Extra int
	// Overtime is the part of the use after the time was up.
	Overtime int
}

func (day Day) used() (sum int) {
	for _, minutes := range day.Minutes {
		sum += minutes
	}
	return sum
}

// DailyUseData is a bar per day, split by series (the computers), with the budget as a line.
type DailyUseData struct {
	Series []string
	Days   []Day
}

// DailyUse draws the use per budget day against the budget: stacked bars by series, the budget
// as a dashed line and a marker above the days with use after the time was up.
func DailyUse(data DailyUseData) string {
	var used, over, overBudget, withOvertime, highest int
	for _, day := range data.Days {
		used += day.used()
		highest = max(highest, day.used(), day.Budget)
		if day.used() > day.Budget {
			overBudget++
		}
		if day.Overtime > 0 {
			withOvertime++
		}
		over += day.Overtime
	}
	if used == 0 {
		return emptyChart
	}

	legend := make([]legendItem, 0, len(data.Series)+2)
	for i, name := range data.Series {
		legend = append(legend, legendItem{"swatch", seriesClass(i), name})
	}
	legend = append(legend, legendItem{"line", "budget", "Budget"})
	if over > 0 {
		legend = append(legend, legendItem{"marker", "overtime", "After the time was up"})
	}

	var body doc
	legendHeight := drawLegend(&body, legend)
	plot := newFrame(&body, legendHeight+plotMargin, 180, highest, minuteSteps, HourMinutes)
	plot.drawAxis()

	first, last := data.Days[0].Date, data.Days[len(data.Days)-1].Date
	// The axis labels leave out the year, unless the range crosses a new year.
	label := shortDate
	if len(first) >= 4 && len(last) >= 4 && first[:4] != last[:4] {
		label = func(date string) string { return date }
	}

	slot := plot.width / float64(len(data.Days))
	barWidth := max(slot*.8, .5)
	labels := make([]string, len(data.Days))
	budgetPath := ""
	for i, day := range data.Days {
		labels[i] = label(day.Date)
		slotStart := plot.left + slot*float64(i)

		body.open("g")
		body.tooltip(dailyTooltip(data.Series, day))
		body.rect(slotStart, plot.top, slot, plot.height, "hit")
		stacked := 0
		for s, minutes := range day.Minutes {
			if minutes == 0 {
				continue
			}
			top := plot.y(float64(stacked + minutes))
			body.rect(slotStart+(slot-barWidth)/2, top, barWidth, plot.y(float64(stacked))-top, seriesClass(s))
			stacked += minutes
		}
		if day.Overtime > 0 {
			x, y := slotStart+slot/2, plot.y(float64(stacked))
			body.leaf("polygon", "class", "overtime", "points", fmt.Sprintf("%s,%s %s,%s %s,%s",
				number(x-3.5), number(y-9), number(x+3.5), number(y-9), number(x), number(y-2)))
		}
		body.close("g")

		budgetY := plot.y(float64(day.Budget))
		if i == 0 {
			budgetPath = fmt.Sprintf("M%s,%s", number(slotStart), number(budgetY))
		} else if day.Budget != data.Days[i-1].Budget {
			budgetPath += fmt.Sprintf("V%s", number(budgetY))
		}
		budgetPath += fmt.Sprintf("H%s", number(slotStart+slot))
	}
	body.leaf("path", "class", "budget", "d", budgetPath)
	plot.drawLabels(labels)

	summary := fmt.Sprintf("Daily use from %s to %s: on average %s a day, over the budget on %d of %d days, use after the time was up on %d days.",
		first, last, HourMinutes(used/len(data.Days)), overBudget, len(data.Days), withOvertime)
	return svg(&body, plot.bottom()+labelRoom, summary) + dailyTable(data, first, last)
}

func dailyTooltip(series []string, day Day) string {
	var parts []string
	for i, minutes := range day.Minutes {
		if minutes > 0 {
			parts = append(parts, fmt.Sprintf("%s %s", series[i], HourMinutes(minutes)))
		}
	}
	text := fmt.Sprintf("%s: %s used", dayName(day.Date), HourMinutes(day.used()))
	if len(parts) > 1 {
		text += " (" + strings.Join(parts, ", ") + ")"
	}
	text += fmt.Sprintf("; budget %s", HourMinutes(day.Budget))
	if day.Extra > 0 {
		text += fmt.Sprintf(", %s of it extra", HourMinutes(day.Extra))
	}
	if day.Overtime > 0 {
		text += fmt.Sprintf("; %s after the time was up", HourMinutes(day.Overtime))
	}
	return text
}

func dailyTable(data DailyUseData, first, last string) string {
	header := append([]string{"Budget day"}, data.Series...)
	header = append(header, "Budget", "Extra minutes in it", "After the time was up")
	rows := make([][]string, len(data.Days))
	for i, day := range data.Days {
		row := []string{day.Date}
		for _, minutes := range day.Minutes {
			row = append(row, HourMinutes(minutes))
		}
		rows[i] = append(row, HourMinutes(day.Budget), HourMinutes(day.Extra), HourMinutes(day.Overtime))
	}
	return table(fmt.Sprintf("Use per budget day, %s to %s, as h:mm", first, last), header, rows)
}
