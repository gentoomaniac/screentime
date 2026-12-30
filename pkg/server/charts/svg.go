// Package charts draws the statistics graphs of the child's page as inline SVG (design/stats.md).
//
// Every function turns plain data into a string of HTML: the SVG, with a tooltip on each element,
// and under it a collapsed table with the same numbers. Nothing here knows the page: the SVG
// carries only class names, and the page's CSS gives them colours (see layout.html), so the
// graphs follow its light and dark mode. All text that comes from the data is escaped.
package charts

import (
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	viewWidth  = 600
	axisLeft   = 46
	plotRight  = 14
	plotMargin = 10 // above the plot, room for markers on the tallest bar
	labelRoom  = 22 // below the plot, for the x axis labels
	legendRow  = 18
)

// minuteSteps and countSteps are the distances between the ticks of an axis a chart may choose
// from. Minutes use steps that read well as h:mm.
var (
	minuteSteps = []int{1, 2, 5, 10, 15, 30, 60, 120, 180, 240, 360, 720, 1200, 3000, 6000, 12000, 30000}
	countSteps  = []int{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000}
)

// emptyChart is what a chart without anything to draw becomes.
const emptyChart = `<p class="chart-empty">Nothing to show in this range.</p>`

// doc builds markup. Attribute values and text are escaped on the way in.
type doc struct{ strings.Builder }

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// number formats a coordinate with at most one decimal.
func number(f float64) string {
	s := strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64)
	if s == "-0" {
		return "0"
	}
	return s
}

func (d *doc) start(tag string, attrs []string) {
	d.WriteString("<" + tag)
	for i := 0; i+1 < len(attrs); i += 2 {
		d.WriteString(" " + attrs[i] + `="` + esc(attrs[i+1]) + `"`)
	}
}

// open writes a start tag; attrs are name and value pairs.
func (d *doc) open(tag string, attrs ...string) {
	d.start(tag, attrs)
	d.WriteString(">")
}

// leaf writes an element without content.
func (d *doc) leaf(tag string, attrs ...string) {
	d.start(tag, attrs)
	d.WriteString("/>")
}

func (d *doc) close(tag string) { d.WriteString("</" + tag + ">") }

func (d *doc) text(s string) { d.WriteString(esc(s)) }

// tooltip is what the browser shows when the pointer rests on the element around it.
func (d *doc) tooltip(s string) {
	d.open("title")
	d.text(s)
	d.close("title")
}

// label writes a text element.
func (d *doc) label(x, y float64, class, anchor, s string) {
	d.open("text", "x", number(x), "y", number(y), "class", class, "text-anchor", anchor)
	d.text(s)
	d.close("text")
}

func (d *doc) rect(x, y, w, h float64, class string) {
	d.leaf("rect", "x", number(x), "y", number(y), "width", number(w), "height", number(h), "class", class)
}

// svg wraps the drawn body.
func svg(body *doc, height float64, summary string) string {
	var d doc
	d.open("svg", "class", "chart", "viewBox", fmt.Sprintf("0 0 %d %s", viewWidth, number(height)), "role", "img", "aria-label", summary)
	d.WriteString(body.String())
	d.close("svg")
	return d.String()
}

// table is the same numbers as text, for screen readers and for exact values. The first cell of
// each row is its header.
func table(caption string, header []string, rows [][]string) string {
	var d doc
	d.open("details", "class", "chart-data")
	d.open("summary")
	d.text("Data table")
	d.close("summary")
	d.open("table")
	d.open("caption")
	d.text(caption)
	d.close("caption")
	d.open("thead")
	d.open("tr")
	for _, cell := range header {
		d.open("th", "scope", "col")
		d.text(cell)
		d.close("th")
	}
	d.close("tr")
	d.close("thead")
	d.open("tbody")
	for _, row := range rows {
		d.open("tr")
		for i, cell := range row {
			cellTag := "td"
			if i == 0 {
				d.open("th", "scope", "row")
				cellTag = "th"
			} else {
				d.open("td")
			}
			d.text(cell)
			d.close(cellTag)
		}
		d.close("tr")
	}
	d.close("tbody")
	d.close("table")
	d.close("details")
	return d.String()
}

// HourMinutes writes minutes as h:mm; more than a day goes on counting hours.
func HourMinutes(minutes int) string {
	return fmt.Sprintf("%d:%02d", minutes/60, minutes%60)
}

func countText(n int) string { return strconv.Itoa(n) }

// dayName is "Tue 2026-12-29" for a budget day, or the text unchanged if it is no date.
func dayName(date string) string {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return day.Format("Mon 2006-01-02")
}

// shortDate drops the year of a date, for axis labels.
func shortDate(date string) string {
	if len(date) < 10 {
		return date
	}
	return date[5:]
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

// tickStep is the smallest of steps that gives at most five intervals up to max.
func tickStep(max int, steps []int) int {
	for _, step := range steps {
		if ceilDiv(max, step) <= 5 {
			return step
		}
	}
	return steps[len(steps)-1]
}

// frame is the plot area of one graph, with a y axis from 0 up to a tick at or above the data.
type frame struct {
	d                        *doc
	left, top, width, height float64
	step, axisMax            int
	format                   func(int) string
}

func newFrame(d *doc, top, height float64, maxValue int, steps []int, format func(int) string) *frame {
	step := tickStep(maxValue, steps)
	return &frame{
		d: d, left: axisLeft, top: top, width: viewWidth - axisLeft - plotRight, height: height,
		step: step, axisMax: max(ceilDiv(maxValue, step), 1) * step, format: format,
	}
}

func (f *frame) y(value float64) float64 {
	return f.top + f.height*(1-value/float64(f.axisMax))
}

func (f *frame) bottom() float64 { return f.top + f.height }

// drawAxis writes the grid lines with their labels.
func (f *frame) drawAxis() {
	for tick := 0; tick <= f.axisMax; tick += f.step {
		y := f.y(float64(tick))
		f.d.leaf("line", "x1", number(f.left), "x2", number(f.left+f.width), "y1", number(y), "y2", number(y), "class", "grid")
		f.d.label(f.left-6, y+4, "tick", "end", f.format(tick))
	}
}

// drawLabels writes the labels of the slots under the plot, as many as fit.
func (f *frame) drawLabels(labels []string) {
	longest := 0
	for _, label := range labels {
		longest = max(longest, len([]rune(label)))
	}
	slot := f.width / float64(len(labels))
	stride := max(int(math.Ceil((float64(longest)*6+8)/slot)), 1)
	for i := 0; i < len(labels); i += stride {
		f.d.label(f.left+slot*(float64(i)+.5), f.bottom()+15, "tick", "middle", labels[i])
	}
}

// legendItem is one entry of a legend; kind is "swatch", "line" or "marker".
type legendItem struct{ kind, class, text string }

// drawLegend writes the entries in rows that fit the width and returns the height they took.
func drawLegend(d *doc, items []legendItem) float64 {
	x, row := float64(axisLeft), 0
	for _, item := range items {
		room := 32 + 6.4*float64(len([]rune(item.text)))
		if x+room > viewWidth && x > axisLeft {
			x, row = axisLeft, row+1
		}
		y := float64(row*legendRow) + 10
		switch item.kind {
		case "line":
			d.leaf("line", "x1", number(x), "x2", number(x+14), "y1", number(y), "y2", number(y), "class", item.class)
		case "marker":
			d.leaf("polygon", "points", fmt.Sprintf("%s,%s %s,%s %s,%s", number(x+1), number(y-5), number(x+13), number(y-5), number(x+7), number(y+3)), "class", item.class)
		default:
			d.rect(x, y-6, 14, 10, item.class)
		}
		d.label(x+19, y+3, "legend", "start", item.text)
		x += room
	}
	return float64(row+1) * legendRow
}

// seriesClass cycles through the eight series colours of the page.
func seriesClass(i int) string { return "s" + strconv.Itoa(i%8) }
