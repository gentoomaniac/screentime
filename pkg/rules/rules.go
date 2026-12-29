// Package rules decides whether a login may be used right now, from the child's rule set
// (design/rules.md). It has no clock, network or database: the caller passes everything in, so
// the server and the offline client get the same answer.
package rules

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	daysPerWeek   = 7
	minutesPerDay = 24 * 60
)

// Window is a span of a calendar day in minutes after midnight: Start inclusive, End exclusive.
type Window struct {
	Start, End int
}

// RuleSet is the child's rules for one login. The per-weekday slices have 7 entries, indexed
// like time.Weekday (0 is Sunday).
type RuleSet struct {
	// ResetMinute is when a budget day starts, in minutes after midnight.
	ResetMinute int
	// BudgetMinutes is indexed by the weekday the budget day starts on.
	BudgetMinutes []int
	// Allowed and Denied are indexed by the calendar weekday of the clock time. A weekday with
	// no allowed windows is open all day.
	Allowed [][]Window
	Denied  [][]Window
}

// Input is everything Evaluate needs to answer for one login at one moment.
type Input struct {
	Rules RuleSet
	// Location is the server's time zone; windows and the reset time are clock times in it.
	Location *time.Location
	Now      time.Time
	// UsedMinutes is the total used on the current budget day; ExtraMinutes the parent's top-up.
	UsedMinutes  int
	ExtraMinutes int
	// Grant is the parent's unlock for a time span; the zero value is none.
	Grant Grant
}

// Grant unlocks the login while Now is before Until: the windows don't apply. Unless Counts is
// set, the budget doesn't apply either (and the caller doesn't count the time used).
type Grant struct {
	Until  time.Time
	Counts bool
}

// Reason says why use is not allowed. When several apply, the first of these wins.
type Reason string

const (
	ReasonNone                 Reason = ""
	ReasonDeniedWindow         Reason = "denied_window"
	ReasonOutsideAllowedWindow Reason = "outside_allowed_window"
	ReasonBudgetUsedUp         Reason = "budget_used_up"
)

// Status is the answer for one moment.
type Status struct {
	// BudgetDay is the date ("YYYY-MM-DD") the budget day started on, and BudgetWeekday its
	// weekday, which picks the budget.
	BudgetDay     string
	BudgetWeekday time.Weekday
	Allowed       bool
	Reason        Reason
	// MinutesLeft is the real budget left; a grant that doesn't count leaves it unchanged.
	MinutesLeft int
	// GrantActive says a grant lifts the rules now, GrantCounts that its time counts to the budget.
	GrantActive bool
	GrantCounts bool
	// NextChange is the next moment to ask again: a window opens or closes, the budget runs out
	// if use continues from now, or a new budget day starts. It can come earlier than the real
	// change (it never skips past midnight or a clock change), never later.
	NextChange time.Time
}

// Validate reports the first thing wrong with the rule set.
func (rs RuleSet) Validate() error {
	if rs.ResetMinute < 0 || rs.ResetMinute >= minutesPerDay {
		return fmt.Errorf("reset minute %d outside 0..%d", rs.ResetMinute, minutesPerDay-1)
	}
	if len(rs.BudgetMinutes) != daysPerWeek {
		return fmt.Errorf("budget has %d weekdays, want %d", len(rs.BudgetMinutes), daysPerWeek)
	}
	for day, minutes := range rs.BudgetMinutes {
		if minutes < 0 {
			return fmt.Errorf("budget for %s is negative: %d", time.Weekday(day), minutes)
		}
	}
	for _, kind := range []struct {
		name    string
		windows [][]Window
	}{{"allowed", rs.Allowed}, {"denied", rs.Denied}} {
		if len(kind.windows) != daysPerWeek {
			return fmt.Errorf("%s windows have %d weekdays, want %d", kind.name, len(kind.windows), daysPerWeek)
		}
		for day, windows := range kind.windows {
			for _, w := range windows {
				if w.Start < 0 || w.End > minutesPerDay || w.Start >= w.End {
					return fmt.Errorf("%s window %d..%d on %s: want 0 <= start < end <= %d",
						kind.name, w.Start, w.End, time.Weekday(day), minutesPerDay)
				}
			}
		}
	}
	return nil
}

// Evaluate answers whether the login may be used at in.Now.
func Evaluate(in Input) (Status, error) {
	if err := in.Rules.Validate(); err != nil {
		return Status{}, err
	}
	if in.Location == nil {
		return Status{}, errors.New("no time zone")
	}
	if in.UsedMinutes < 0 {
		return Status{}, fmt.Errorf("used minutes %d is negative", in.UsedMinutes)
	}
	if in.ExtraMinutes < 0 {
		return Status{}, fmt.Errorf("extra minutes %d is negative", in.ExtraMinutes)
	}

	now := in.Now.In(in.Location)
	year, month, day := now.Date()
	clockAt := func(day, minute int) time.Time {
		return time.Date(year, month, day, 0, minute, 0, 0, in.Location)
	}

	// The budget day started at the latest reset not after now: today's, or else yesterday's.
	// Comparing instants, not clock minutes, keeps it monotonic when the clock repeats an hour.
	budgetStartDay := day
	if now.Before(clockAt(day, in.Rules.ResetMinute)) {
		budgetStartDay--
	}
	budgetDate := time.Date(year, month, budgetStartDay, 0, 0, 0, 0, time.UTC)
	nextReset := clockAt(budgetStartDay+1, in.Rules.ResetMinute)

	// Windows follow the weekday of the clock time, the budget the weekday the budget day started on.
	weekday := int(now.Weekday())
	budgetWeekday := budgetDate.Weekday()
	minutesLeft := max(0, in.Rules.BudgetMinutes[budgetWeekday]+in.ExtraMinutes-in.UsedMinutes)

	// Windows are compared by the clock, so a skipped or repeated hour needs no special case.
	minuteOfDay := now.Hour()*60 + now.Minute()
	inWindow := func(windows []Window) bool {
		return slices.ContainsFunc(windows, func(w Window) bool { return w.Start <= minuteOfDay && minuteOfDay < w.End })
	}
	inAllowedWindow := len(in.Rules.Allowed[weekday]) == 0 || inWindow(in.Rules.Allowed[weekday])
	inDeniedWindow := inWindow(in.Rules.Denied[weekday])

	// A clock minute is reached after the same number of real minutes only while the zone offset
	// stays. The end of the zone period is a candidate too, so a clock jump is never stepped over.
	// The start of the local clock minute; Truncate would cut UTC minutes, which differ in zones
	// whose offset has seconds.
	thisMinute := now.Add(-time.Duration(now.Second())*time.Second - time.Duration(now.Nanosecond()))
	edgeAt := func(minute int) time.Time {
		return thisMinute.Add(time.Duration(minute-minuteOfDay) * time.Minute)
	}
	_, zoneEnd := now.ZoneBounds()
	nextChange := earliest(nextReset, zoneEnd, now)
	nextChange = earliest(nextChange, edgeAt(minutesPerDay), now)
	for _, windows := range [][]Window{in.Rules.Allowed[weekday], in.Rules.Denied[weekday]} {
		for _, w := range windows {
			nextChange = earliest(earliest(nextChange, edgeAt(w.Start), now), edgeAt(w.End), now)
		}
	}

	status := Status{
		BudgetDay:     budgetDate.Format(time.DateOnly),
		BudgetWeekday: budgetWeekday,
		MinutesLeft:   minutesLeft,
		GrantActive:   now.Before(in.Grant.Until),
		GrantCounts:   in.Grant.Counts,
	}
	budgetApplies := !status.GrantActive || status.GrantCounts
	if status.GrantActive {
		nextChange = earliest(nextChange, in.Grant.Until, now)
	}
	switch {
	case inDeniedWindow && !status.GrantActive:
		status.Reason = ReasonDeniedWindow
	case !inAllowedWindow && !status.GrantActive:
		status.Reason = ReasonOutsideAllowedWindow
	case minutesLeft == 0 && budgetApplies:
		status.Reason = ReasonBudgetUsedUp
	default:
		status.Allowed = true
		if budgetApplies {
			nextChange = earliest(nextChange, now.Add(time.Duration(minutesLeft)*time.Minute), now)
		}
	}
	status.NextChange = nextChange
	return status, nil
}

// earliest returns the earlier of current and candidate, ignoring a candidate not after now
// (which includes the zero time ZoneBounds gives for a zone that never changes).
func earliest(current, candidate, now time.Time) time.Time {
	if candidate.After(now) && candidate.Before(current) {
		return candidate
	}
	return current
}
