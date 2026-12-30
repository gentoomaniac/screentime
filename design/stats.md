# Statistics

Decided with the user on 2026-12-30.

The server keeps the history and the child's page shows it as graphs: server-rendered SVG, no
JavaScript, like the rest of the web page. A range switch (7, 30, 90 days, 1 year) is a plain link.

## Graphs on the child's page

- **Daily use vs budget:** a bar per budget day, split by computer, the day's budget (with extra
  minutes) as a line, minutes used after the time was up marked on top.
- **Time of day:** a heatmap of weekday by hour (server time zone): how many minutes were used in
  each hour, averaged over the range.
- **Weekly and monthly totals:** total and average per day for each week and month, as bars, with
  the trend.
- **Requests and grants:** per week, requests made, approved and denied, and the minutes granted
  (counting and not counting).

## Data

- Daily use and overtime per login and budget day: already kept.
- **Per hour:** the client also counts used seconds per wall-clock hour (server time zone, from
  the stored answer) and reports whole minutes per login, budget day and hour, the current and
  previous budget day like the totals; the server keeps the larger value per hour.
  Daylight saving: when the clocks go back, the repeated hour is one slot of at most 60 minutes
  (the client caps it, the server caps what it is sent); the day's hours then add up to less than
  its used minutes. When they go forward, the skipped hour is empty.
- **Requests and grants:** every request and grant is kept as a history row (who, when, span,
  counts or not, approved or denied), not only the open one.

## Settings

- **Retention:** on the web page (settings), default 1 year; choices 90 days, 1 year, 2 years,
  forever. Older history is deleted once a day.
- **Per child on/off:** default on. Off keeps only what enforcement needs (the current and
  previous budget day) and no hourly data; turning it off deletes that child's history after a
  confirm.

## Store queries for the graphs (T17 part 1, `pkg/store/stats.go`)

All take the child and a range of budget days `firstBudgetDay` to `lastBudgetDay`, both included
(`YYYY-MM-DD`). Pass the child's current budget day as the last one: the queries keep out what a
client with a clock in the future reported. Rows are sparse (days or weeks with nothing are absent)
unless said. Only the shared budget counts toward `BudgetPerDay`; the used minutes include logins
with an own budget. Everything runs on a `*store.Tx`.

```go
// Daily use per computer (the stacked bars); ordered by day, then computer name.
UsedMinutesPerComputer(childID int64, first, last string) ([]ComputerDay, error)
type ComputerDay struct { BudgetDay, Computer string; Minutes int }

// Daily budget line, every day of the range. Base is the weekday's budget by today's rules (rule
// history is not kept), Extra what the parent added; Total() is the line.
BudgetPerDay(childID int64, first, last string) ([]DayBudget, error)
type DayBudget struct { BudgetDay string; Base, Extra int }

// Minutes used after the time was up, per day (the marks on top of the bars); days without are absent.
OvertimeMinutes(childID int64, first, last string) (map[string]int, error)

// Time of day: minutes summed by time.Weekday (Sunday 0) and hour, plus how many budget days of the
// range fall on each weekday (all of them, also without use), so the average is Minutes/Days.
// The weekday is that of the budget day, so with a reset after midnight the early hours of
// "Tuesday" are those after Monday's reset, on the calendar's Tuesday.
HourHeatmap(childID int64, first, last string) (HourHeatmap, error)
type HourHeatmap struct { Minutes [7][24]int; Days [7]int }

// Weekly (Monday first) and monthly totals, derived in Go from UsedMinutesPerComputer's rows for
// the same range. Every period the range touches is listed; Days is how many of the range's days
// fall in it (the first and last may be short), so the average per day is Minutes/Days.
WeeklyTotals(days []ComputerDay, first, last string) ([]PeriodTotal, error)
MonthlyTotals(days []ComputerDay, first, last string) ([]PeriodTotal, error)
type PeriodTotal struct { Start string; Days, Minutes int } // Start: the Monday, or the 1st

// Requests per week by state, by when they were made, in the server time zone; the range is
// the calendar days first to last. Weeks with none are absent.
RequestsPerWeek(childID int64, first, last string, loc *time.Location) ([]WeekRequests, error)
type WeekRequests struct { WeekStart string; Made, Approved, Denied, Pending int }

// Minutes granted per week, by the week the grant began in: counting and not counting toward the
// limit. A grant ended early counts for as long as it ran.
GrantedPerWeek(childID int64, first, last string, loc *time.Location) ([]WeekGrants, error)
type WeekGrants struct { WeekStart string; CountingMinutes, NotCountingMinutes int }
```

The time zone is the server's (`Web.location`). The grant history behind `GrantedPerWeek` is also
readable as rows with `GrantHistory(childID)`.

## How the graphs are drawn (T17 part 2)

- **`pkg/server/charts`:** pure functions from plain data to a string of HTML, no library. Each
  returns an inline `<svg>` and under it a collapsed `<details>` with the same numbers as a table.
  The markup is built with `encoding/xml` escaping, so a computer name like `<script>&"'` is only
  text. Golden files in `testdata/` pin the output (`go test ./pkg/server/charts -update`).
- **Colours:** the SVG names only classes (`s0`..`s7` for series, `budget`, `overtime`, `heat`,
  `approved`, `denied`, `pending`, ...); `layout.html` gives them colours as CSS variables, with a
  dark set under `prefers-color-scheme`. Text and grid lines use `currentColor`. The heatmap is one
  colour at a varying `fill-opacity`, so it works on both backgrounds.
- **Tooltips:** every day, week and heatmap cell is a `<g>` with a `<title>` (exact values, as
  h:mm) and a transparent rectangle over its whole column, so thin bars can be hovered. No
  JavaScript. Each SVG has `role="img"` and an `aria-label` with a one-line summary.
- **Axes:** minutes use tick steps that read as h:mm (up to 15 and 30 minutes, then 1, 2, 3, 4, 6,
  12 hours, ...), at most five intervals; the axis ends on a tick at or above the data, so a
  25-hour day just gets a taller axis. Day labels are thinned to what fits, and carry the year only
  if the range crosses a new year.
- **Totals trend:** a least-squares line through the totals of the whole weeks (or months). The
  first and last period are often partial: they are drawn lighter and left out of the fit. With
  fewer than two whole periods there is no trend line. The monthly chart appears when the range
  touches two months or more.
- **Page:** `?range=7d|30d|90d|1y` (default 30d, anything else is 400) are budget days ending
  today. The graphs add about seven statements to a page view; weeks and months are derived in Go
  from the usage rows. With nothing recorded in the range the graphs give way to a short note; with
  statistics off there is only a note and the button to turn them on.
- **Measured:** one year of use on three computers renders in about 16 ms (276 KB of HTML), see
  `BenchmarkStatisticsOfAYear`; the aim is under 200 ms, the test only bounds it at 1 s.
- **Colour meaning:** computer series use blues, purple, teal and amber, never green or red. Green,
  red and amber mean approved, denied and pending requests, which also differ by fill (solid,
  stripes, dashed outline). Granted minutes are blue, solid if they count and hatched if not.
