package client

import (
	"fmt"
	"time"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// UserStatus is what the client works out for one user at one moment, from local state alone.
type UserStatus struct {
	// Managed is false if the server has given no rules for the user: nothing is limited, and
	// the rest of the status is empty.
	Managed bool
	rules.Status
}

// Status works out whether uid may be used at now, as design/protocol.md describes for the
// offline case. On the budget day of the server's answer it counts down from the answer's
// minutes left by what was used since; on a later one the answer's rules give the new weekday's
// full budget, since what other computers use is unknown.
func (s State) Status(uid uint32, now time.Time) (UserStatus, error) {
	user := s.Users[uid]
	if user == nil || user.Answer == nil {
		return UserStatus{}, nil
	}
	answer := user.Answer
	input := rules.Input{Rules: answer.Rules, Location: user.Rules.Location(), Now: now, Grant: answer.Grant}

	// Which budget day it is decides what was used, so ask once for the day, then again for the status.
	status, err := rules.Evaluate(input)
	if err != nil {
		return UserStatus{}, fmt.Errorf("uid %d: %w", uid, err)
	}
	usedNow := user.UsedSeconds[status.BudgetDay]
	if status.BudgetDay != answer.BudgetDay {
		input.UsedMinutes = int(usedNow / 60)
	} else {
		// Whole minutes, like the server counts them, so this agrees with what it would answer.
		usedSince := max(0, usedNow/60-answer.UsedSecondsAtAnswer/60)
		minutesLeft := max(0, answer.MinutesLeft-int(usedSince))
		// The rules know budget, extra and used minutes, not "minutes left": express it as one of
		// the latter two.
		budget := answer.Rules.BudgetMinutes[status.BudgetWeekday]
		if minutesLeft >= budget {
			input.ExtraMinutes = minutesLeft - budget
		} else {
			input.UsedMinutes = budget - minutesLeft
		}
	}
	if status, err = rules.Evaluate(input); err != nil {
		return UserStatus{}, fmt.Errorf("uid %d: %w", uid, err)
	}
	return UserStatus{Managed: true, Status: status}, nil
}

// Status is State.Status for the counted state.
func (c *Counter) Status(uid uint32, now time.Time) (UserStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.Status(uid, now)
}
