package charts

import (
	"encoding/xml"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// usedGoldens are the golden files the tests asked for, to find the ones no test uses.
var usedGoldens = map[string]bool{}

// TestMain fails a whole-package run if testdata holds a golden file no test uses. A run of a
// few tests (-run) or -update cannot know that, so it skips the check.
func TestMain(m *testing.M) {
	flag.Parse()
	code := m.Run()
	if code == 0 && !*update && flag.Lookup("test.run").Value.String() == "" {
		files, _ := filepath.Glob(filepath.Join("testdata", "*.golden.html"))
		for _, file := range files {
			if name := strings.TrimSuffix(filepath.Base(file), ".golden.html"); !usedGoldens[name] {
				fmt.Fprintf(os.Stderr, "orphan golden file %s: no test uses it\n", file)
				code = 1
			}
		}
	}
	os.Exit(code)
}

// golden compares got with testdata/<name>.golden.html; -update rewrites the file. The output must
// also be well-formed XML, which the HTML here is, apart from the wrapping.
func golden(t *testing.T, name, got string) {
	t.Helper()
	usedGoldens[name] = true
	path := filepath.Join("testdata", name+".golden.html")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), got); diff != "" {
		t.Errorf("%s differs from the golden file (-want +got; run with -update to accept):\n%s", name, diff)
	}
	decoder := xml.NewDecoder(strings.NewReader("<root>" + got + "</root>"))
	for {
		if _, err := decoder.Token(); err != nil {
			if err.Error() != "EOF" {
				t.Errorf("%s is not well-formed: %v", name, err)
			}
			break
		}
	}
}

// days makes n budget days from start; minutes gives the use of one computer on day i.
func days(start string, n int, minutes func(i int) []int) []Day {
	first, _ := time.Parse(time.DateOnly, start)
	out := make([]Day, n)
	for i := range out {
		out[i] = Day{Date: first.AddDate(0, 0, i).Format(time.DateOnly), Minutes: minutes(i), Budget: 120}
	}
	return out
}

func TestDailyUse(t *testing.T) {
	cases := map[string]DailyUseData{
		"daily_empty":      {},
		"daily_no_use":     {Series: []string{"desk"}, Days: days("2026-12-01", 3, func(int) []int { return []int{0} })},
		"daily_single_day": {Series: []string{"desk", "laptop"}, Days: days("2026-12-29", 1, func(int) []int { return []int{50, 25} })},
		"daily_year": {Series: []string{"desk", "laptop", "tablet"}, Days: days("2026-01-01", 365, func(i int) []int {
			return []int{(i * 7) % 90, (i * 13) % 50, (i * 3) % 30}
		})},
		// Clocks went back: the budget day has 25 hours, and use can pass 24:00.
		"daily_25_hour_day": {Series: []string{"desk"}, Days: days("2026-10-24", 3, func(i int) []int { return []int{[]int{100, 1500, 90}[i]} })},
		"daily_new_year":    {Series: []string{"desk"}, Days: days("2026-12-30", 4, func(i int) []int { return []int{40 + i} })},
		"daily_overtime": {Series: []string{"desk"}, Days: func() []Day {
			d := days("2026-12-26", 4, func(i int) []int { return []int{60 + i*30} })
			d[2].Overtime, d[2].Extra, d[2].Budget = 20, 30, 150
			d[3].Overtime = 45
			return d
		}()},
		"daily_hostile_names": {Series: []string{`<script>&"'`}, Days: days("2026-12-29", 2, func(int) []int { return []int{30} })},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) { golden(t, name, DailyUse(data)) })
	}
}

func TestHostileNamesAreEscaped(t *testing.T) {
	got := DailyUse(DailyUseData{Series: []string{`<script>&"'`}, Days: days("2026-12-29", 1, func(int) []int { return []int{30} })})
	if strings.Contains(got, "<script") {
		t.Errorf("an unescaped tag got through:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;&amp;&#34;&#39;") {
		t.Errorf("the name is not in the output, escaped:\n%s", got)
	}
}

func TestHeatMap(t *testing.T) {
	var busy Heat
	for weekday := range 7 {
		busy.Days[weekday] = 4
		for hour := 15; hour < 20; hour++ {
			busy.Minutes[weekday][hour] = 4 * (hour - 10) * 2
		}
	}
	busy.Minutes[time.Saturday][10] = 4 * 60 // a full hour on every Saturday
	cases := map[string]Heat{
		"heat_empty":  {},
		"heat_no_use": {Days: [7]int{1, 1, 1, 1, 1, 1, 1}},
		"heat_busy":   busy,
		// Minutes but no day of the range on the weekday: nothing to average, and no NaN.
		"heat_minutes_without_days": {Minutes: [7][24]int{time.Monday: {9: 30}}},
		"heat_one_day":              {Minutes: [7][24]int{time.Monday: {9: 90}}, Days: [7]int{time.Monday: 1}},
	}
	for name, heat := range cases {
		t.Run(name, func(t *testing.T) { golden(t, name, HeatMap(heat)) })
	}
}

func TestTotals(t *testing.T) {
	weeks := TotalsData{Noun: "week", Periods: []Period{
		{Label: "12-14", Name: "Week of 2025-12-14", Days: 3, Minutes: 200, Partial: true},
		{Label: "12-21", Name: "Week of 2025-12-21", Days: 7, Minutes: 600},
		{Label: "12-28", Name: "Week of 2025-12-28", Days: 7, Minutes: 700},
		{Label: "01-04", Name: "Week of 2026-01-04", Days: 7, Minutes: 900},
		{Label: "01-11", Name: "Week of 2026-01-11", Days: 2, Minutes: 100, Partial: true},
	}}
	cases := map[string]TotalsData{
		"totals_empty":      {Noun: "week"},
		"totals_weeks":      weeks,
		"totals_one_week":   {Noun: "week", Periods: weeks.Periods[1:2]},
		"totals_falling":    {Noun: "month", Periods: []Period{{Label: "2026-01", Name: "January 2026", Days: 31, Minutes: 3000}, {Label: "2026-02", Name: "February 2026", Days: 28, Minutes: 1000}}},
		"totals_hostile":    {Noun: "week", Periods: []Period{{Label: "<b>", Name: `<script>&"'`, Days: 7, Minutes: 60}}},
		"totals_big_months": {Noun: "month", Periods: []Period{{Label: "a", Name: "a", Days: 31, Minutes: 43000}, {Label: "b", Name: "b", Days: 30, Minutes: 20000}, {Label: "c", Name: "c", Days: 31, Minutes: 40000}}},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) { golden(t, name, Totals(data)) })
	}
}

func TestTotalsSummaryNamesTheLargestTotalNotTheAxis(t *testing.T) {
	// The trend line runs on to the last, partial week and ends at 6:40, above every bar.
	got := Totals(TotalsData{Noun: "week", Periods: []Period{
		{Label: "a", Name: "a", Days: 7, Minutes: 100},
		{Label: "b", Name: "b", Days: 7, Minutes: 200},
		{Label: "c", Name: "c", Days: 7, Minutes: 300},
		{Label: "d", Name: "d", Days: 2, Minutes: 50, Partial: true},
	}})
	if !strings.Contains(got, "the most 5:00.") {
		t.Errorf("the label does not name the largest total, 5:00:\n%s", got)
	}
}

func TestRequests(t *testing.T) {
	cases := map[string]RequestsData{
		"requests_empty": {},
		"requests_weeks": {Weeks: []Week{
			{Label: "12-14", Name: "Week of 2026-12-14"},
			{Label: "12-21", Name: "Week of 2026-12-21", Approved: 3, Denied: 1, Pending: 1, CountingMinutes: 90, FreeMinutes: 30},
			{Label: "12-28", Name: "Week of 2026-12-28", Approved: 1, FreeMinutes: 180},
		}},
		"requests_only_grants": {Weeks: []Week{{Label: "12-28", Name: "Week of 2026-12-28", CountingMinutes: 15}}},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) { golden(t, name, Requests(data)) })
	}
}

func TestTickStep(t *testing.T) {
	cases := []struct {
		max   int
		steps []int
		want  int
	}{
		{0, minuteSteps, 1},
		{5, minuteSteps, 1},
		{6, minuteSteps, 2},
		{61, minuteSteps, 15},
		{150, minuteSteps, 30},
		{1500, minuteSteps, 360},
		{44640, minuteSteps, 12000},
		{10_000_000, minuteSteps, 30000}, // beyond the list: the largest step, never a failure
		{7, countSteps, 2},
		{100, countSteps, 20},
	}
	for _, c := range cases {
		t.Run(fmt.Sprint(c.max, "/", c.want), func(t *testing.T) {
			if got := tickStep(c.max, c.steps); got != c.want {
				t.Errorf("tickStep(%d) = %d, want %d", c.max, got, c.want)
			}
		})
	}
}

func TestHourMinutes(t *testing.T) {
	for minutes, want := range map[int]string{0: "0:00", 5: "0:05", 75: "1:15", 1500: "25:00"} {
		if got := HourMinutes(minutes); got != want {
			t.Errorf("HourMinutes(%d) = %q, want %q", minutes, got, want)
		}
	}
}

func TestFitTrend(t *testing.T) {
	got, ok := fitTrend([]Period{{Minutes: 100}, {Minutes: 999, Partial: true}, {Minutes: 300}, {Minutes: 400}})
	if !ok || got.slope != 100 || got.intercept != 100 {
		t.Errorf("fitTrend = %+v, %v; want slope 100 and intercept 100, skipping the partial period", got, ok)
	}
	if _, ok := fitTrend([]Period{{Minutes: 100}, {Minutes: 5, Partial: true}}); ok {
		t.Error("one whole period is no trend")
	}
}
