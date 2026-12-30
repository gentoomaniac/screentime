package charts

import (
	"fmt"
	"time"
)

// Heat is the use by weekday (time.Weekday, Sunday 0) and hour: the minutes of the range, and
// how many budget days of the range fall on each weekday.
type Heat struct {
	Minutes [7][24]int
	Days    [7]int
}

// average is the minutes used in that hour on an average such weekday.
func (h Heat) average(weekday, hour int) float64 {
	if h.Days[weekday] == 0 {
		return 0
	}
	return float64(h.Minutes[weekday][hour]) / float64(h.Days[weekday])
}

const (
	heatCellHeight = 20
	heatLevels     = 5
)

// weekdaysMondayFirst is the row order of the heatmap.
var weekdaysMondayFirst = [7]time.Weekday{
	time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday,
}

// HeatMap draws the weekdays as rows, Monday first, and the hours as columns. A cell is the
// stronger the more minutes were used in that hour on an average such day.
func HeatMap(heat Heat) string {
	highest := 0.0
	for weekday := range heat.Minutes {
		for hour := range heat.Minutes[weekday] {
			highest = max(highest, heat.average(weekday, hour))
		}
	}
	if highest == 0 {
		return emptyChart
	}

	const top = 16.0 // the hour labels
	cellWidth := float64(viewWidth-axisLeft-plotRight) / 24
	var body doc
	for hour := range 24 {
		body.label(axisLeft+cellWidth*(float64(hour)+.5), top-4, "tick", "middle", fmt.Sprint(hour))
	}
	for row, weekday := range weekdaysMondayFirst {
		y := top + float64(row*heatCellHeight)
		body.label(axisLeft-6, y+heatCellHeight/2+4, "tick", "end", weekday.String()[:3])
		for hour := range 24 {
			average := heat.average(int(weekday), hour)
			body.open("g")
			body.tooltip(fmt.Sprintf("%s %02d:00-%02d:00: %s a day on average, over %s",
				weekday, hour, (hour+1)%24, HourMinutes(int(average+.5)), dayCount(heat.Days[weekday], weekday)))
			body.leaf("rect", "x", number(axisLeft+cellWidth*float64(hour)), "y", number(y),
				"width", number(cellWidth), "height", fmt.Sprint(heatCellHeight), "class", "heat",
				"fill-opacity", number(average/highest))
			body.close("g")
		}
	}

	legendTop := top + 7*heatCellHeight + 14
	body.label(axisLeft, legendTop+9, "legend", "start", "Minutes in the hour, on an average day:")
	scaleLeft := float64(axisLeft + 215)
	for level := 0; level <= heatLevels; level++ {
		share := float64(level) / heatLevels
		body.open("g")
		body.tooltip(HourMinutes(int(share*highest + .5)))
		body.leaf("rect", "x", number(scaleLeft+float64(level)*22), "y", number(legendTop), "width", "22", "height", "12",
			"class", "heat", "fill-opacity", number(share))
		body.close("g")
	}
	body.label(scaleLeft+(heatLevels+1)*22+6, legendTop+9, "legend", "start", "0 to "+HourMinutes(int(highest+.5)))

	summary := fmt.Sprintf("Use by weekday and hour: the busiest hour averages %s (h:mm) on a %s.", HourMinutes(int(highest+.5)), busiestWeekday(heat))
	return svg(&body, legendTop+18, summary) + heatTable(heat)
}

// dayCount is "1 Monday" or "4 Mondays".
func dayCount(n int, weekday time.Weekday) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", weekday)
	}
	return fmt.Sprintf("%d %ss", n, weekday)
}

// busiestWeekday is the weekday whose busiest hour averages the most.
func busiestWeekday(heat Heat) time.Weekday {
	best, bestAverage := time.Sunday, -1.0
	for _, weekday := range weekdaysMondayFirst {
		for hour := range 24 {
			if average := heat.average(int(weekday), hour); average > bestAverage {
				best, bestAverage = weekday, average
			}
		}
	}
	return best
}

func heatTable(heat Heat) string {
	header := []string{"Weekday"}
	for hour := range 24 {
		header = append(header, fmt.Sprintf("%02d:00", hour))
	}
	rows := make([][]string, 7)
	for row, weekday := range weekdaysMondayFirst {
		rows[row] = []string{weekday.String()}
		for hour := range 24 {
			rows[row] = append(rows[row], HourMinutes(int(heat.average(int(weekday), hour)+.5)))
		}
	}
	return table("Average use per hour, as h:mm", header, rows)
}
