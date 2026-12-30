package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// statsFixture is Anna with two logins on two computers and Ben with one, all reporting on the
// days around the turn of the year 2026/27, which starts in a week (Monday 2026-12-28) and a month
// (December) and ends in another (January).
type statsFixture struct {
	anna, ben            Child
	annaDesk, annaLaptop Login
	benDesk              Login
}

func newStatsFixture(t *testing.T, tx *Tx) statsFixture {
	t.Helper()
	var f statsFixture
	var err error
	if f.anna, err = tx.AddChild("Anna"); err != nil {
		t.Fatal(err)
	}
	if f.ben, err = tx.AddChild("Ben"); err != nil {
		t.Fatal(err)
	}
	// Anna's budget is the weekday's number times 10 minutes: Sunday 0, Monday 10, ... Saturday 60.
	f.anna.Rules.BudgetMinutes = []int{0, 10, 20, 30, 40, 50, 60}
	if err := tx.UpdateChild(f.anna); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"desk", "laptop"} {
		if _, _, err := tx.AddComputer(name); err != nil {
			t.Fatal(err)
		}
	}
	if f.annaDesk, err = tx.LinkLogin("Anna", "desk", 1000, nil); err != nil {
		t.Fatal(err)
	}
	if f.annaLaptop, err = tx.LinkLogin("Anna", "laptop", 1000, nil); err != nil {
		t.Fatal(err)
	}
	if f.benDesk, err = tx.LinkLogin("Ben", "desk", 1001, nil); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f statsFixture) report(t *testing.T, tx *Tx, login Login, day string, minutes, overtime int, hours map[int]int) {
	t.Helper()
	if err := tx.RecordReport(login.ID, day, minutes, overtime, false, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if err := tx.RecordHours(login.ID, day, hours); err != nil {
		t.Fatal(err)
	}
}

func inStatsTx(t *testing.T, test func(tx *Tx, f statsFixture)) {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		test(tx, newStatsFixture(t, tx))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUsedMinutesPerComputerSumsTheLoginsOfTheChildInTheRange(t *testing.T) {
	inStatsTx(t, func(tx *Tx, f statsFixture) {
		f.report(t, tx, f.annaDesk, "2026-12-27", 99, 0, nil) // before the range
		f.report(t, tx, f.annaDesk, "2026-12-28", 30, 0, nil)
		f.report(t, tx, f.annaLaptop, "2026-12-28", 20, 0, nil)
		f.report(t, tx, f.annaLaptop, "2026-12-30", 15, 0, nil)
		f.report(t, tx, f.benDesk, "2026-12-28", 77, 0, nil)  // another child
		f.report(t, tx, f.annaDesk, "2026-12-31", 99, 0, nil) // after the current budget day

		got, err := tx.UsedMinutesPerComputer(f.anna.ID, "2026-12-28", "2026-12-30")
		if err != nil {
			t.Fatal(err)
		}

		want := []ComputerDay{
			{"2026-12-28", "desk", 30}, {"2026-12-28", "laptop", 20}, {"2026-12-30", "laptop", 15},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("minutes per computer (-want +got):\n%s", diff)
		}
	})
}

func TestBudgetPerDayIsTheWeekdaysBudgetPlusExtraForEveryDayOfTheRange(t *testing.T) {
	inStatsTx(t, func(tx *Tx, f statsFixture) {
		for _, extra := range []struct {
			day     string
			minutes int
		}{{"2026-12-27", 5}, {"2026-12-29", 15}, {"2026-12-29", 10}, {"2027-01-01", 99}} {
			if err := tx.AddExtraMinutes(f.anna.ID, extra.day, extra.minutes); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.AddExtraMinutes(f.ben.ID, "2026-12-28", 44); err != nil {
			t.Fatal(err)
		}

		got, err := tx.BudgetPerDay(f.anna.ID, "2026-12-28", "2026-12-31")
		if err != nil {
			t.Fatal(err)
		}

		// 2026-12-28 is a Monday.
		want := []DayBudget{
			{BudgetDay: "2026-12-28", Base: 10},
			{BudgetDay: "2026-12-29", Base: 20, Extra: 25},
			{BudgetDay: "2026-12-30", Base: 30},
			{BudgetDay: "2026-12-31", Base: 40},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("budget per day (-want +got):\n%s", diff)
		}
		if got[1].Total() != 45 {
			t.Errorf("total of the 29th = %d, want 45", got[1].Total())
		}
	})
}

func TestOvertimeMinutesPerDayCoversTheGraph(t *testing.T) {
	inStatsTx(t, func(tx *Tx, f statsFixture) {
		f.report(t, tx, f.annaDesk, "2026-12-29", 50, 5, nil)
		f.report(t, tx, f.annaLaptop, "2026-12-29", 10, 2, nil)
		f.report(t, tx, f.annaDesk, "2026-12-30", 50, 0, nil)

		got, err := tx.OvertimeMinutes(f.anna.ID, "2026-12-28", "2026-12-30")
		if err != nil {
			t.Fatal(err)
		}

		if diff := cmp.Diff(map[string]int{"2026-12-29": 7}, got); diff != "" {
			t.Errorf("overtime (-want +got):\n%s", diff)
		}
	})
}

func TestHourHeatmapSumsByWeekdayAndCountsTheDaysOfEachWeekday(t *testing.T) {
	inStatsTx(t, func(tx *Tx, f statsFixture) {
		// Two Mondays (the 21st and the 28th) and one Tuesday in the range 2026-12-21 to 2026-12-29.
		f.report(t, tx, f.annaDesk, "2026-12-21", 0, 0, map[int]int{9: 20, 10: 5})
		f.report(t, tx, f.annaDesk, "2026-12-28", 0, 0, map[int]int{9: 10, 23: 1})
		f.report(t, tx, f.annaLaptop, "2026-12-28", 0, 0, map[int]int{9: 15})
		f.report(t, tx, f.annaDesk, "2026-12-29", 0, 0, map[int]int{0: 7})
		f.report(t, tx, f.annaDesk, "2026-12-20", 0, 0, map[int]int{9: 99}) // before the range
		f.report(t, tx, f.benDesk, "2026-12-28", 0, 0, map[int]int{9: 77})  // another child
		f.report(t, tx, f.annaDesk, "2026-12-30", 0, 0, map[int]int{9: 99}) // after the current day

		got, err := tx.HourHeatmap(f.anna.ID, "2026-12-21", "2026-12-29")
		if err != nil {
			t.Fatal(err)
		}

		var want HourHeatmap
		want.Minutes[time.Monday][9] = 20 + 10 + 15
		want.Minutes[time.Monday][10] = 5
		want.Minutes[time.Monday][23] = 1
		want.Minutes[time.Tuesday][0] = 7
		// 9 days: Monday 21st to Tuesday 29th.
		want.Days = [7]int{time.Sunday: 1, time.Monday: 2, time.Tuesday: 2, time.Wednesday: 1, time.Thursday: 1, time.Friday: 1, time.Saturday: 1}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("heatmap (-want +got):\n%s", diff)
		}
	})
}

func TestWeeklyAndMonthlyTotalsAddTheDaysUpAndCountTheDaysOfTheRange(t *testing.T) {
	used := []ComputerDay{
		{"2026-12-27", "desk", 30}, // a Sunday, the last day of its week
		{"2026-12-28", "desk", 10},
		{"2026-12-28", "laptop", 5},
		{"2026-12-31", "desk", 20},
		{"2027-01-03", "laptop", 40},
	}

	weekly, err := WeeklyTotals(used, "2026-12-26", "2027-01-04")
	if err != nil {
		t.Fatal(err)
	}
	wantWeekly := []PeriodTotal{
		{Start: "2026-12-21", Days: 2, Minutes: 30},
		{Start: "2026-12-28", Days: 7, Minutes: 75},
		{Start: "2027-01-04", Days: 1},
	}
	if diff := cmp.Diff(wantWeekly, weekly); diff != "" {
		t.Errorf("weekly totals (-want +got):\n%s", diff)
	}

	monthly, err := MonthlyTotals(used, "2026-12-26", "2027-01-04")
	if err != nil {
		t.Fatal(err)
	}
	wantMonthly := []PeriodTotal{
		{Start: "2026-12-01", Days: 6, Minutes: 65},
		{Start: "2027-01-01", Days: 4, Minutes: 40},
	}
	if diff := cmp.Diff(wantMonthly, monthly); diff != "" {
		t.Errorf("monthly totals (-want +got):\n%s", diff)
	}
}

func TestRequestsPerWeekCountsByStateInTheServersTimeZone(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	inStatsTx(t, func(tx *Tx, f statsFixture) {
		now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
		for _, request := range []struct {
			id    string
			made  time.Time
			state RequestState
		}{
			{"e", time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), RequestApproved}, // before the range
			// Sunday 2026-12-27 23:30 UTC is Monday 00:30 in Berlin: it belongs to the week after.
			{"a", time.Date(2026, 12, 27, 23, 30, 0, 0, time.UTC), RequestApproved},
			{"b", time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC), RequestDenied},
			{"c", time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC), RequestPending},
			{"d", time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC), RequestApproved},
			{"f", time.Date(2027, 1, 6, 0, 0, 0, 0, berlin), RequestApproved}, // after the range
		} {
			if _, err := tx.OfferRequest(f.anna.ID, TimeRequest{ID: request.id, SpanMinutes: 15, Made: request.made}, now); err != nil {
				t.Fatal(err)
			}
			if request.state != RequestPending {
				// Only the newest request can be answered: answer each right after offering.
				if ok, err := tx.AnswerRequest(f.anna.ID, request.id, request.state, 15, now); err != nil || !ok {
					t.Fatalf("answer %s: %v, %v", request.id, ok, err)
				}
			}
		}
		if _, err := tx.OfferRequest(f.ben.ID, TimeRequest{ID: "ben", SpanMinutes: 15, Made: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)}, now); err != nil {
			t.Fatal(err)
		}

		got, err := tx.RequestsPerWeek(f.anna.ID, "2026-12-27", "2027-01-05", berlin)
		if err != nil {
			t.Fatal(err)
		}

		want := []WeekRequests{
			{WeekStart: "2026-12-28", Made: 3, Approved: 1, Denied: 1, Pending: 1},
			{WeekStart: "2027-01-04", Made: 1, Approved: 1},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("requests per week (-want +got):\n%s", diff)
		}
	})
}

func TestGrantedPerWeekAddsUpTheTimeCountingAndNotCounting(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	inStatsTx(t, func(tx *Tx, f statsFixture) {
		monday := time.Date(2026, 12, 28, 12, 0, 0, 0, berlin)
		for _, grant := range []struct {
			child Child
			from  time.Time
			span  time.Duration
			count bool
			endAt time.Duration // when it was ended early, after from; 0 for never
		}{
			{f.anna, time.Date(2026, 12, 20, 9, 0, 0, 0, berlin), time.Hour, true, 0}, // before the range
			// Sunday 23:30 in Berlin: it ran into the Monday, but belongs to the week it began in.
			{f.anna, time.Date(2026, 12, 27, 23, 30, 0, 0, berlin), time.Hour, true, 0},
			{f.anna, monday, time.Hour, true, 0},
			{f.ben, monday, time.Hour, true, 0},
			// Both ended after 30 minutes and 30 seconds: 61 minutes together, not 30 + 30.
			{f.anna, monday.Add(24 * time.Hour), 2 * time.Hour, false, 30*time.Minute + 30*time.Second},
			{f.anna, monday.Add(25 * time.Hour), time.Hour, false, 30*time.Minute + 30*time.Second},
			{f.anna, time.Date(2027, 1, 5, 9, 0, 0, 0, berlin), 15 * time.Minute, true, 0},
		} {
			if err := tx.SetGrant(grant.child.ID, rules.Grant{Until: grant.from.Add(grant.span), Counts: grant.count}, grant.from, ""); err != nil {
				t.Fatal(err)
			}
			if grant.endAt != 0 {
				if err := tx.EndGrant(grant.child.ID, grant.from.Add(grant.endAt)); err != nil {
					t.Fatal(err)
				}
			}
		}

		got, err := tx.GrantedPerWeek(f.anna.ID, "2026-12-27", "2027-01-05", berlin)
		if err != nil {
			t.Fatal(err)
		}

		want := []WeekGrants{
			{WeekStart: "2026-12-21", CountingMinutes: 60},
			{WeekStart: "2026-12-28", CountingMinutes: 60, NotCountingMinutes: 61},
			{WeekStart: "2027-01-04", CountingMinutes: 15},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("granted per week (-want +got):\n%s", diff)
		}
	})
}

func TestStatsQueriesRefuseABadBudgetDay(t *testing.T) {
	inStatsTx(t, func(tx *Tx, f statsFixture) {
		if _, err := tx.BudgetPerDay(f.anna.ID, "yesterday", "2026-12-29"); err == nil {
			t.Error("BudgetPerDay took a bad first day")
		}
		if _, err := tx.HourHeatmap(f.anna.ID, "2026-12-28", "soon"); err == nil {
			t.Error("HourHeatmap took a bad last day")
		}
		if _, err := WeeklyTotals(nil, "2026-12-28", "soon"); err == nil {
			t.Error("WeeklyTotals took a bad last day")
		}
		if _, err := tx.RequestsPerWeek(f.anna.ID, "x", "2026-12-29", time.UTC); err == nil {
			t.Error("RequestsPerWeek took a bad first day")
		}
		if _, err := tx.GrantedPerWeek(f.anna.ID, "2026-12-28", "x", time.UTC); err == nil {
			t.Error("GrantedPerWeek took a bad last day")
		}
	})
}
