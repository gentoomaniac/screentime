package charts

import "fmt"

// Week is one week of the requests and grants graph.
type Week struct {
	Label, Name                  string
	Approved, Denied, Pending    int
	CountingMinutes, FreeMinutes int // granted minutes that count toward the limit, and that do not
}

// RequestsData is the requests for more time and the minutes granted, per week.
type RequestsData struct{ Weeks []Week }

// Requests draws two graphs one above the other: the requests per week by what became of them,
// as grouped bars, and the minutes granted per week, stacked by whether they count.
func Requests(data RequestsData) string {
	var requests, granted, mostRequests, mostGranted int
	for _, week := range data.Weeks {
		count := week.Approved + week.Denied + week.Pending
		requests += count
		mostRequests = max(mostRequests, week.Approved, week.Denied, week.Pending)
		granted += week.CountingMinutes + week.FreeMinutes
		mostGranted = max(mostGranted, week.CountingMinutes+week.FreeMinutes)
	}
	if requests+granted == 0 {
		return emptyChart
	}

	var body doc
	drawPatterns(&body)
	legendHeight := drawLegend(&body, []legendItem{
		{"swatch", "approved", "Approved"},
		{"swatch", "denied", "Denied"},
		{"swatch", "pending", "Pending"},
		{"swatch", "granted", "Granted, counts toward the limit"},
		{"swatch", "free", "Granted, does not count"},
	})
	labels := make([]string, len(data.Weeks))
	for i, week := range data.Weeks {
		labels[i] = week.Label
	}

	body.label(axisLeft, legendHeight+plotMargin+4, "panel", "start", "Requests per week")
	counts := newFrame(&body, legendHeight+plotMargin+12, 110, mostRequests, countSteps, countText)
	counts.drawAxis()
	slot := counts.width / float64(len(data.Weeks))
	barWidth := max(slot*.8/3, .5)
	for i, week := range data.Weeks {
		body.open("g")
		body.tooltip(fmt.Sprintf("%s: %d approved, %d denied, %d pending", week.Name, week.Approved, week.Denied, week.Pending))
		body.rect(counts.left+slot*float64(i), counts.top, slot, counts.height, "hit")
		for k, bar := range []struct {
			class string
			value int
		}{{"approved", week.Approved}, {"denied", week.Denied}, {"pending", week.Pending}} {
			top := counts.y(float64(bar.value))
			body.rect(counts.left+slot*(float64(i)+.1)+barWidth*float64(k), top, barWidth, counts.bottom()-top, bar.class)
		}
		body.close("g")
	}
	counts.drawLabels(labels)

	minutesTop := counts.bottom() + labelRoom + plotMargin
	body.label(axisLeft, minutesTop+4, "panel", "start", "Minutes granted per week")
	minutes := newFrame(&body, minutesTop+12, 110, mostGranted, minuteSteps, HourMinutes)
	minutes.drawAxis()
	for i, week := range data.Weeks {
		body.open("g")
		body.tooltip(fmt.Sprintf("%s: %s granted, %s counting toward the limit, %s not", week.Name,
			HourMinutes(week.CountingMinutes+week.FreeMinutes), HourMinutes(week.CountingMinutes), HourMinutes(week.FreeMinutes)))
		body.rect(minutes.left+slot*float64(i), minutes.top, slot, minutes.height, "hit")
		counting := minutes.y(float64(week.CountingMinutes))
		all := minutes.y(float64(week.CountingMinutes + week.FreeMinutes))
		x, width := minutes.left+slot*(float64(i)+.1), slot*.8
		body.rect(x, counting, width, minutes.bottom()-counting, "granted")
		body.rect(x, all, width, counting-all, "free")
		body.close("g")
	}
	minutes.drawLabels(labels)

	summary := fmt.Sprintf("Requests and grants per week: %d requests and %s granted in %d weeks.", requests, HourMinutes(granted), len(data.Weeks))
	return svg(&body, minutes.bottom()+labelRoom, summary) + requestsTable(data)
}

func requestsTable(data RequestsData) string {
	rows := make([][]string, len(data.Weeks))
	for i, week := range data.Weeks {
		rows[i] = []string{
			week.Name, countText(week.Approved), countText(week.Denied), countText(week.Pending),
			HourMinutes(week.CountingMinutes), HourMinutes(week.FreeMinutes),
		}
	}
	return table("Requests and granted time per week", []string{"Week", "Approved", "Denied", "Pending", "Granted, counting", "Granted, not counting"}, rows)
}

// drawPatterns defines the fills that tell the bars apart without colour: stripes for the denied
// requests and a hatch for the granted time that does not count. The page's CSS colours their
// parts and points the classes denied and free at them.
func drawPatterns(d *doc) {
	d.open("defs")
	for _, p := range []struct{ id, base, line string }{{"stripes", "denied-base", "stripe"}, {"hatch", "free-base", "hatch"}} {
		d.open("pattern", "id", p.id, "width", "6", "height", "6", "patternUnits", "userSpaceOnUse", "patternTransform", "rotate(45)")
		d.leaf("rect", "width", "6", "height", "6", "class", p.base)
		d.leaf("line", "x1", "0", "y1", "0", "x2", "0", "y2", "6", "class", p.line, "stroke-width", "2.5")
		d.close("pattern")
	}
	d.close("defs")
}
