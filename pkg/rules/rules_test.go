package rules

import (
	"testing"
	"time"
)

var stockholm = mustLocation("Europe/Stockholm")

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// at parses an RFC 3339 instant, so tests state the offset and DST cases are unambiguous.
func at(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// sameStatus compares whole statuses; NextChange by instant, as its time zone is not part of the answer.
func sameStatus(got, want Status) bool {
	sameTime := got.NextChange.Equal(want.NextChange)
	got.NextChange, want.NextChange = time.Time{}, time.Time{}
	return sameTime && got == want
}

// rulesWith returns a rule set with 120 minutes every day, no windows and reset at midnight,
// changed by modify.
func rulesWith(modify func(*RuleSet)) RuleSet {
	rs := RuleSet{
		BudgetMinutes: []int{120, 120, 120, 120, 120, 120, 120},
		Allowed:       make([][]Window, 7),
		Denied:        make([][]Window, 7),
	}
	if modify != nil {
		modify(&rs)
	}
	return rs
}

const (
	sun = int(time.Sunday)
	mon = int(time.Monday)
	tue = int(time.Tuesday)
	wed = int(time.Wednesday)
	sat = int(time.Saturday)
)

func hours(h int) int { return h * 60 }

func TestEvaluate(t *testing.T) {
	// 2026-12-29 is a Tuesday; Stockholm is UTC+1 then.
	tests := []struct {
		name         string
		rules        RuleSet
		now          string
		used, extra  int
		grant        Grant
		want         Status
		wantNextTime string
	}{
		{
			name:         "open day at midnight reset, budget counts down",
			rules:        rulesWith(nil),
			now:          "2026-12-29T10:00:00+01:00",
			used:         30,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 90},
			wantNextTime: "2026-12-29T11:30:00+01:00",
		},
		{
			name:         "evening play before midnight counts to the evening's budget day",
			rules:        rulesWith(func(rs *RuleSet) { rs.ResetMinute = hours(4); rs.BudgetMinutes[tue] = 60 }),
			now:          "2026-12-29T23:30:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 60},
			wantNextTime: "2026-12-30T00:00:00+01:00",
		},
		{
			name:         "after midnight and before reset still the previous budget day",
			rules:        rulesWith(func(rs *RuleSet) { rs.ResetMinute = hours(4); rs.BudgetMinutes[tue] = 60; rs.BudgetMinutes[wed] = 200 }),
			now:          "2026-12-30T01:00:00+01:00",
			used:         10,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 50},
			wantNextTime: "2026-12-30T01:50:00+01:00",
		},
		{
			name: "budget follows the weekday the budget day starts on, windows the clock weekday",
			rules: rulesWith(func(rs *RuleSet) {
				rs.ResetMinute = hours(4)
				rs.BudgetMinutes[sat] = 90
				rs.BudgetMinutes[sun] = 30
				rs.Allowed[sun] = []Window{{hours(10), hours(12)}}
			}),
			now:          "2026-12-27T01:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-26", BudgetWeekday: time.Saturday, Reason: ReasonOutsideAllowedWindow, MinutesLeft: 90},
			wantNextTime: "2026-12-27T04:00:00+01:00",
		},
		{
			name:         "new budget day at reset time uses the new weekday's budget",
			rules:        rulesWith(func(rs *RuleSet) { rs.ResetMinute = hours(4); rs.BudgetMinutes[wed] = 45 }),
			now:          "2026-12-30T04:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-30", BudgetWeekday: time.Wednesday, Allowed: true, MinutesLeft: 45},
			wantNextTime: "2026-12-30T04:45:00+01:00",
		},
		{
			name:         "reset ahead ends the budget day",
			rules:        rulesWith(func(rs *RuleSet) { rs.ResetMinute = hours(4) }),
			now:          "2026-12-29T03:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-28", BudgetWeekday: time.Monday, Allowed: true, MinutesLeft: 120},
			wantNextTime: "2026-12-29T04:00:00+01:00",
		},
		{
			name: "denied window inside allowed window wins",
			rules: rulesWith(func(rs *RuleSet) {
				rs.Allowed[tue] = []Window{{hours(9), hours(17)}}
				rs.Denied[tue] = []Window{{hours(12), hours(13)}}
			}),
			now:          "2026-12-29T12:30:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonDeniedWindow, MinutesLeft: 120},
			wantNextTime: "2026-12-29T13:00:00+01:00",
		},
		{
			name: "denied window ends exclusive",
			rules: rulesWith(func(rs *RuleSet) {
				rs.Allowed[tue] = []Window{{hours(9), hours(17)}}
				rs.Denied[tue] = []Window{{hours(12), hours(13)}}
			}),
			now:          "2026-12-29T13:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 120},
			wantNextTime: "2026-12-29T15:00:00+01:00",
		},
		{
			name:         "denied window on an otherwise open day",
			rules:        rulesWith(func(rs *RuleSet) { rs.Denied[tue] = []Window{{hours(8), hours(9)}} }),
			now:          "2026-12-29T07:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 120},
			wantNextTime: "2026-12-29T08:00:00+01:00",
		},
		{
			name:         "between two allowed windows",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(11)}, {hours(15), hours(17)}} }),
			now:          "2026-12-29T12:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonOutsideAllowedWindow, MinutesLeft: 120},
			wantNextTime: "2026-12-29T15:00:00+01:00",
		},
		{
			name:         "second allowed window start is inclusive",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(11)}, {hours(15), hours(17)}} }),
			now:          "2026-12-29T15:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 120},
			wantNextTime: "2026-12-29T17:00:00+01:00",
		},
		{
			name:         "first allowed window end is exclusive",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(11)}, {hours(15), hours(17)}} }),
			now:          "2026-12-29T11:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonOutsideAllowedWindow, MinutesLeft: 120},
			wantNextTime: "2026-12-29T15:00:00+01:00",
		},
		{
			name:         "window closes before the budget would run out",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(11)}} }),
			now:          "2026-12-29T10:30:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 120},
			wantNextTime: "2026-12-29T11:00:00+01:00",
		},
		{
			name:         "budget runs out before the window closes",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(17)}} }),
			now:          "2026-12-29T16:30:00+01:00",
			used:         105,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 15},
			wantNextTime: "2026-12-29T16:45:00+01:00",
		},
		{
			name:         "budget used up inside a window still reports the window end",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(17)}} }),
			now:          "2026-12-29T10:00:00+01:00",
			used:         120,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonBudgetUsedUp},
			wantNextTime: "2026-12-29T17:00:00+01:00",
		},
		{
			name:         "overspent budget counts as none left",
			rules:        rulesWith(func(rs *RuleSet) { rs.ResetMinute = hours(4) }),
			now:          "2026-12-29T10:00:00+01:00",
			used:         500,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonBudgetUsedUp},
			wantNextTime: "2026-12-30T00:00:00+01:00",
		},
		{
			name:         "extra minutes keep the login going",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(17)}} }),
			now:          "2026-12-29T10:00:00+01:00",
			used:         120,
			extra:        15,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 15},
			wantNextTime: "2026-12-29T10:15:00+01:00",
		},
		{
			name:         "denied window beats used up budget",
			rules:        rulesWith(func(rs *RuleSet) { rs.Denied[tue] = []Window{{hours(9), hours(10)}} }),
			now:          "2026-12-29T09:30:00+01:00",
			used:         120,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonDeniedWindow},
			wantNextTime: "2026-12-29T10:00:00+01:00",
		},
		{
			name:         "outside allowed window beats used up budget",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(9), hours(17)}} }),
			now:          "2026-12-29T08:00:00+01:00",
			used:         120,
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonOutsideAllowedWindow},
			wantNextTime: "2026-12-29T09:00:00+01:00",
		},
		{
			name:         "window ending at 1440 lasts until midnight",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(20), minutesPerDay}}; rs.BudgetMinutes[tue] = 600 }),
			now:          "2026-12-29T23:59:00+01:00",
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 600},
			wantNextTime: "2026-12-30T00:00:00+01:00",
		},
		{
			name: "window ending at 1440 does not carry into the next day",
			rules: rulesWith(func(rs *RuleSet) {
				rs.Allowed[tue] = []Window{{hours(20), minutesPerDay}}
				rs.Allowed[wed] = []Window{{hours(8), hours(9)}}
			}),
			now:          "2026-12-30T00:00:00+01:00",
			want:         Status{BudgetDay: "2026-12-30", BudgetWeekday: time.Wednesday, Reason: ReasonOutsideAllowedWindow, MinutesLeft: 120},
			wantNextTime: "2026-12-30T08:00:00+01:00",
		},
		{
			name: "monday has no windows while the budget day still belongs to sunday",
			rules: rulesWith(func(rs *RuleSet) {
				rs.ResetMinute = hours(4)
				rs.Allowed[sun] = []Window{{hours(10), hours(12)}}
				rs.BudgetMinutes[sun] = 20
			}),
			now:          "2026-12-28T01:00:00+01:00",
			used:         5,
			want:         Status{BudgetDay: "2026-12-27", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 15},
			wantNextTime: "2026-12-28T01:15:00+01:00",
		},
		{
			name:         "spring forward: window opens at the first valid 03:00",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[sun] = []Window{{hours(3), hours(5)}} }),
			now:          "2026-03-29T01:30:00+01:00",
			want:         Status{BudgetDay: "2026-03-29", BudgetWeekday: time.Sunday, Reason: ReasonOutsideAllowedWindow, MinutesLeft: 120},
			wantNextTime: "2026-03-29T03:00:00+02:00",
		},
		{
			name:         "spring forward: window starting in the skipped hour is not stepped over",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[sun] = []Window{{hours(2) + 30, hours(5)}} }),
			now:          "2026-03-29T01:30:00+01:00",
			want:         Status{BudgetDay: "2026-03-29", BudgetWeekday: time.Sunday, Reason: ReasonOutsideAllowedWindow, MinutesLeft: 120},
			wantNextTime: "2026-03-29T03:00:00+02:00",
		},
		{
			name:         "spring forward: 03:10 is after 02:30 on the clock, so the window is open",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[sun] = []Window{{hours(2) + 30, hours(5)}} }),
			now:          "2026-03-29T03:10:00+02:00",
			want:         Status{BudgetDay: "2026-03-29", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 120},
			wantNextTime: "2026-03-29T05:00:00+02:00",
		},
		{
			name: "spring forward: reset inside the skipped hour, before it takes effect",
			rules: rulesWith(func(rs *RuleSet) {
				rs.ResetMinute = hours(2) + 30
				rs.BudgetMinutes[sat] = 50
				rs.BudgetMinutes[sun] = 70
			}),
			now:          "2026-03-29T03:10:00+02:00",
			want:         Status{BudgetDay: "2026-03-28", BudgetWeekday: time.Saturday, Allowed: true, MinutesLeft: 50},
			wantNextTime: "2026-03-29T03:30:00+02:00",
		},
		{
			name: "spring forward: reset inside the skipped hour, after it took effect",
			rules: rulesWith(func(rs *RuleSet) {
				rs.ResetMinute = hours(2) + 30
				rs.BudgetMinutes[sat] = 50
				rs.BudgetMinutes[sun] = 70
			}),
			now:          "2026-03-29T03:40:00+02:00",
			want:         Status{BudgetDay: "2026-03-29", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 70},
			wantNextTime: "2026-03-29T04:50:00+02:00",
		},
		{
			name:         "fall back: window over the repeated hour, first pass",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[sun] = []Window{{hours(2), hours(3)}}; rs.BudgetMinutes[sun] = 600 }),
			now:          "2026-10-25T02:10:00+02:00",
			want:         Status{BudgetDay: "2026-10-25", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 600},
			wantNextTime: "2026-10-25T02:00:00+01:00",
		},
		{
			name:         "fall back: window over the repeated hour, second pass",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[sun] = []Window{{hours(2), hours(3)}}; rs.BudgetMinutes[sun] = 600 }),
			now:          "2026-10-25T02:10:00+01:00",
			want:         Status{BudgetDay: "2026-10-25", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 600},
			wantNextTime: "2026-10-25T03:00:00+01:00",
		},
		{
			// Go resolves the repeated 02:30 to its second pass, so the reset happens once.
			name: "fall back: reset inside the repeated hour, first pass is before it",
			rules: rulesWith(func(rs *RuleSet) {
				rs.ResetMinute = hours(2) + 30
				rs.BudgetMinutes[sat] = 50
				rs.BudgetMinutes[sun] = 70
			}),
			now:          "2026-10-25T02:10:00+02:00",
			want:         Status{BudgetDay: "2026-10-24", BudgetWeekday: time.Saturday, Allowed: true, MinutesLeft: 50},
			wantNextTime: "2026-10-25T02:00:00+01:00",
		},
		{
			name: "fall back: reset inside the repeated hour, second pass is still before it",
			rules: rulesWith(func(rs *RuleSet) {
				rs.ResetMinute = hours(2) + 30
				rs.BudgetMinutes[sat] = 50
				rs.BudgetMinutes[sun] = 70
			}),
			now:          "2026-10-25T02:10:00+01:00",
			want:         Status{BudgetDay: "2026-10-24", BudgetWeekday: time.Saturday, Allowed: true, MinutesLeft: 50},
			wantNextTime: "2026-10-25T02:30:00+01:00",
		},
		{
			name: "fall back: reset inside the repeated hour, after it took effect",
			rules: rulesWith(func(rs *RuleSet) {
				rs.ResetMinute = hours(2) + 30
				rs.BudgetMinutes[sat] = 50
				rs.BudgetMinutes[sun] = 70
			}),
			now:          "2026-10-25T02:40:00+01:00",
			want:         Status{BudgetDay: "2026-10-25", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 70},
			wantNextTime: "2026-10-25T03:50:00+01:00",
		},
		{
			name:         "grant lifts a closed allowed window until it ends",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(16), hours(18)}} }),
			now:          "2026-12-29T10:00:00+01:00",
			used:         30,
			grant:        Grant{Until: at(t, "2026-12-29T11:00:00+01:00"), Counts: true},
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 90, GrantActive: true, GrantCounts: true},
			wantNextTime: "2026-12-29T11:00:00+01:00",
		},
		{
			name:         "grant ending inside a denied window it lifts",
			rules:        rulesWith(func(rs *RuleSet) { rs.Denied[tue] = []Window{{hours(9), hours(12)}} }),
			now:          "2026-12-29T10:00:00+01:00",
			grant:        Grant{Until: at(t, "2026-12-29T10:30:00+01:00"), Counts: true},
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 120, GrantActive: true, GrantCounts: true},
			wantNextTime: "2026-12-29T10:30:00+01:00",
		},
		{
			name:         "grant ending before the allowed window closes is the next change",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(10), hours(10) + 20}} }),
			now:          "2026-12-29T10:00:00+01:00",
			grant:        Grant{Until: at(t, "2026-12-29T10:15:00+01:00"), Counts: true},
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 120, GrantActive: true, GrantCounts: true},
			wantNextTime: "2026-12-29T10:15:00+01:00",
		},
		{
			name:         "grant that has ended is ignored",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(16), hours(18)}} }),
			now:          "2026-12-29T10:00:00+01:00",
			grant:        Grant{Until: at(t, "2026-12-29T10:00:00+01:00")},
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonOutsideAllowedWindow, MinutesLeft: 120},
			wantNextTime: "2026-12-29T16:00:00+01:00",
		},
		{
			name:         "counting grant with an empty budget is not allowed",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(16), hours(18)}} }),
			now:          "2026-12-29T10:00:00+01:00",
			used:         120,
			grant:        Grant{Until: at(t, "2026-12-29T11:00:00+01:00"), Counts: true},
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Reason: ReasonBudgetUsedUp, GrantActive: true, GrantCounts: true},
			wantNextTime: "2026-12-29T11:00:00+01:00",
		},
		{
			name:         "non-counting grant with an empty budget is allowed",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{hours(16), hours(18)}} }),
			now:          "2026-12-29T10:00:00+01:00",
			used:         120,
			grant:        Grant{Until: at(t, "2026-12-29T11:00:00+01:00")},
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, GrantActive: true},
			wantNextTime: "2026-12-29T11:00:00+01:00",
		},
		{
			name:         "non-counting grant reports the real budget and does not run it down",
			rules:        rulesWith(nil),
			now:          "2026-12-29T10:00:00+01:00",
			used:         100,
			grant:        Grant{Until: at(t, "2026-12-29T12:00:00+01:00")},
			want:         Status{BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 20, GrantActive: true},
			wantNextTime: "2026-12-29T12:00:00+01:00",
		},
		{
			name:         "grant across the reset: the reset is the next change",
			rules:        rulesWith(func(rs *RuleSet) { rs.ResetMinute = hours(4) }),
			now:          "2026-12-29T03:30:00+01:00",
			used:         120,
			grant:        Grant{Until: at(t, "2026-12-29T05:00:00+01:00")},
			want:         Status{BudgetDay: "2026-12-28", BudgetWeekday: time.Monday, Allowed: true, GrantActive: true},
			wantNextTime: "2026-12-29T04:00:00+01:00",
		},
		{
			name:         "grant over the spring forward gap: the clock jump is the next change",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[sun] = []Window{{hours(10), hours(12)}} }),
			now:          "2026-03-29T01:30:00+01:00",
			grant:        Grant{Until: at(t, "2026-03-29T03:30:00+02:00"), Counts: true},
			want:         Status{BudgetDay: "2026-03-29", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 120, GrantActive: true, GrantCounts: true},
			wantNextTime: "2026-03-29T03:00:00+02:00",
		},
		{
			name:         "grant ending in the repeated hour after fall back",
			rules:        rulesWith(func(rs *RuleSet) { rs.Allowed[sun] = []Window{{hours(10), hours(12)}} }),
			now:          "2026-10-25T02:30:00+01:00",
			grant:        Grant{Until: at(t, "2026-10-25T02:40:00+01:00")},
			want:         Status{BudgetDay: "2026-10-25", BudgetWeekday: time.Sunday, Allowed: true, MinutesLeft: 120, GrantActive: true},
			wantNextTime: "2026-10-25T02:40:00+01:00",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.want.NextChange = at(t, tt.wantNextTime)
			got, err := Evaluate(Input{
				Rules: tt.rules, Location: stockholm, Now: at(t, tt.now),
				UsedMinutes: tt.used, ExtraMinutes: tt.extra, Grant: tt.grant,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !sameStatus(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestEvaluateReadsNowInTheRulesTimeZone(t *testing.T) {
	// 23:30 UTC on Tuesday is already 00:30 Wednesday in Stockholm.
	rules := rulesWith(func(rs *RuleSet) { rs.BudgetMinutes[tue] = 10; rs.BudgetMinutes[wed] = 20 })
	got, err := Evaluate(Input{Rules: rules, Location: stockholm, Now: at(t, "2026-12-29T23:30:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	want := Status{
		BudgetDay: "2026-12-30", BudgetWeekday: time.Wednesday, Allowed: true, MinutesLeft: 20,
		NextChange: at(t, "2026-12-30T00:50:00+01:00"),
	}
	if !sameStatus(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestEvaluateFindsEdgesInZonesWithSecondOffsets(t *testing.T) {
	// Local clock minutes start 30 seconds off the UTC minutes here, as in some historical zones.
	zone := time.FixedZone("plus30s", 30)
	rules := rulesWith(func(rs *RuleSet) { rs.Allowed[tue] = []Window{{Start: hours(9), End: hours(9) + 1}} })
	// 09:00:10 UTC is 09:00:40 local; the window closes at 09:01:00 local, 09:00:30 UTC.
	got, err := Evaluate(Input{Rules: rules, Location: zone, Now: at(t, "2026-12-29T09:00:10Z")})
	if err != nil {
		t.Fatal(err)
	}
	want := Status{
		BudgetDay: "2026-12-29", BudgetWeekday: time.Tuesday, Allowed: true, MinutesLeft: 120,
		NextChange: at(t, "2026-12-29T09:00:30Z"),
	}
	if !sameStatus(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestEvaluateRefusesBadInput(t *testing.T) {
	now := at(t, "2026-12-29T10:00:00+01:00")
	t.Run("invalid rules", func(t *testing.T) {
		got, err := Evaluate(Input{Rules: RuleSet{ResetMinute: -1}, Location: stockholm, Now: now})
		if err == nil || err.Error() != "reset minute -1 outside 0..1439" {
			t.Errorf("error = %v", err)
		}
		if got != (Status{}) {
			t.Errorf("status %+v, want zero", got)
		}
	})
	t.Run("negative used minutes", func(t *testing.T) {
		_, err := Evaluate(Input{Rules: rulesWith(nil), Location: stockholm, Now: now, UsedMinutes: -1})
		if err == nil || err.Error() != "used minutes -1 is negative" {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("negative extra minutes", func(t *testing.T) {
		_, err := Evaluate(Input{Rules: rulesWith(nil), Location: stockholm, Now: now, ExtraMinutes: -1})
		if err == nil || err.Error() != "extra minutes -1 is negative" {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("no time zone", func(t *testing.T) {
		got, err := Evaluate(Input{Rules: rulesWith(nil), Now: now})
		if err == nil || err.Error() != "no time zone" {
			t.Errorf("error = %v", err)
		}
		if got != (Status{}) {
			t.Errorf("status %+v, want zero", got)
		}
	})
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*RuleSet)
		wantErr string
	}{
		{"valid", nil, ""},
		{"window covering the whole day", func(rs *RuleSet) { rs.Allowed[sun] = []Window{{0, 1440}} }, ""},
		{"last reset minute", func(rs *RuleSet) { rs.ResetMinute = 1439 }, ""},
		{"zero budget", func(rs *RuleSet) { rs.BudgetMinutes[mon] = 0 }, ""},
		{"negative reset", func(rs *RuleSet) { rs.ResetMinute = -1 }, "reset minute -1 outside 0..1439"},
		{"reset at 1440", func(rs *RuleSet) { rs.ResetMinute = 1440 }, "reset minute 1440 outside 0..1439"},
		{"six budgets", func(rs *RuleSet) { rs.BudgetMinutes = rs.BudgetMinutes[:6] }, "budget has 6 weekdays, want 7"},
		{"no budgets", func(rs *RuleSet) { rs.BudgetMinutes = nil }, "budget has 0 weekdays, want 7"},
		{"negative budget", func(rs *RuleSet) { rs.BudgetMinutes[wed] = -5 }, "budget for Wednesday is negative: -5"},
		{"six allowed days", func(rs *RuleSet) { rs.Allowed = rs.Allowed[:6] }, "allowed windows have 6 weekdays, want 7"},
		{"eight denied days", func(rs *RuleSet) { rs.Denied = append(rs.Denied, nil) }, "denied windows have 8 weekdays, want 7"},
		{"empty window", func(rs *RuleSet) { rs.Allowed[mon] = []Window{{600, 600}} }, "allowed window 600..600 on Monday: want 0 <= start < end <= 1440"},
		{"backwards window", func(rs *RuleSet) { rs.Denied[sat] = []Window{{700, 600}} }, "denied window 700..600 on Saturday: want 0 <= start < end <= 1440"},
		{"negative start", func(rs *RuleSet) { rs.Allowed[tue] = []Window{{-1, 600}} }, "allowed window -1..600 on Tuesday: want 0 <= start < end <= 1440"},
		{"end past midnight", func(rs *RuleSet) { rs.Allowed[sun] = []Window{{600, 1441}} }, "allowed window 600..1441 on Sunday: want 0 <= start < end <= 1440"},
		{"second window bad", func(rs *RuleSet) { rs.Denied[wed] = []Window{{60, 120}, {300, 200}} }, "denied window 300..200 on Wednesday: want 0 <= start < end <= 1440"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := rulesWith(tt.modify).Validate()
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || err.Error() != tt.wantErr):
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
