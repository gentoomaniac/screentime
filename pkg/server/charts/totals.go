package charts

import (
	"fmt"
	"math"
)

// Period is a week or a month of the totals graph.
type Period struct {
	Label string // on the axis
	Name  string // in the tooltip, such as "Week of 2026-12-28"
	Days  int    // days of the range in the period
	// Minutes used in those days.
	Minutes int
	// Partial is a period the range covers only in part; it is drawn lighter and left out of the
	// trend.
	Partial bool
}

// TotalsData is the use per period, such as weeks. Noun is what a period is called ("week").
type TotalsData struct {
	Noun    string
	Periods []Period
}

// Totals draws a bar per period with the total use, and the trend: the least-squares line through
// the totals of the whole periods.
func Totals(data TotalsData) string {
	highest, total := 0, 0
	for _, period := range data.Periods {
		highest = max(highest, period.Minutes)
		total += period.Minutes
	}
	if total == 0 {
		return emptyChart
	}

	largest := highest
	trend, hasTrend := fitTrend(data.Periods)
	if hasTrend {
		highest = max(highest, int(trend.at(0)+.5), int(trend.at(float64(len(data.Periods)-1))+.5))
	}

	legend := []legendItem{{"swatch", "s0", "Total per " + data.Noun}}
	if hasTrend {
		legend = append(legend, legendItem{"line", "trend", "Trend"})
	}
	var body doc
	legendHeight := drawLegend(&body, legend)
	plot := newFrame(&body, legendHeight+plotMargin, 150, highest, minuteSteps, HourMinutes)
	plot.drawAxis()

	slot := plot.width / float64(len(data.Periods))
	barWidth := max(slot*.7, .5)
	labels := make([]string, len(data.Periods))
	for i, period := range data.Periods {
		labels[i] = period.Label
		class := "s0"
		if period.Partial {
			class += " partial"
		}
		tip := fmt.Sprintf("%s: %s in %d days, %s a day", period.Name, HourMinutes(period.Minutes), period.Days, HourMinutes(period.Minutes/max(period.Days, 1)))
		if period.Partial {
			tip += " (only part of it is in the range)"
		}
		body.open("g")
		body.tooltip(tip)
		body.rect(plot.left+slot*float64(i), plot.top, slot, plot.height, "hit")
		top := plot.y(float64(period.Minutes))
		body.rect(plot.left+slot*(float64(i)+.5)-barWidth/2, top, barWidth, plot.bottom()-top, class)
		body.close("g")
	}
	summary := fmt.Sprintf("Use per %s: %d %ss, the most %s.", data.Noun, len(data.Periods), data.Noun, HourMinutes(largest))
	if hasTrend {
		body.open("g")
		body.tooltip(fmt.Sprintf("Trend: %+d minutes per %s", int(math.Round(trend.slope)), data.Noun))
		body.leaf("line", "class", "trend", "x1", number(plot.left+slot*.5), "x2", number(plot.left+slot*(float64(len(data.Periods))-.5)),
			"y1", number(plot.y(max(trend.at(0), 0))), "y2", number(plot.y(max(trend.at(float64(len(data.Periods)-1)), 0))))
		body.close("g")
		direction := "down or flat"
		if trend.slope > 0 {
			direction = "up"
		}
		summary += " The trend is " + direction + "."
	}
	plot.drawLabels(labels)
	return svg(&body, plot.bottom()+labelRoom, summary) + totalsTable(data)
}

// line is minutes = intercept + slope * period index.
type line struct{ intercept, slope float64 }

func (l line) at(index float64) float64 { return l.intercept + l.slope*index }

// fitTrend is the least-squares line through the totals of the whole periods; there is none
// with fewer than two of them.
func fitTrend(periods []Period) (line, bool) {
	var n, sumX, sumY, sumXY, sumXX float64
	for i, period := range periods {
		if period.Partial {
			continue
		}
		x, y := float64(i), float64(period.Minutes)
		n, sumX, sumY, sumXY, sumXX = n+1, sumX+x, sumY+y, sumXY+x*y, sumXX+x*x
	}
	if n < 2 {
		return line{}, false
	}
	slope := (n*sumXY - sumX*sumY) / (n*sumXX - sumX*sumX)
	return line{intercept: (sumY - slope*sumX) / n, slope: slope}, true
}

func totalsTable(data TotalsData) string {
	rows := make([][]string, len(data.Periods))
	for i, period := range data.Periods {
		rows[i] = []string{period.Name, countText(period.Days), HourMinutes(period.Minutes), HourMinutes(period.Minutes / max(period.Days, 1))}
	}
	return table("Use per "+data.Noun+", as h:mm", []string{"Period", "Days in range", "Total", "Average per day"}, rows)
}
