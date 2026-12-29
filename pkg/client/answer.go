package client

import (
	"fmt"
	"time"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
)

// Answer is what the server's last answer said about one user, in plain types so the state file
// does not depend on the protocol. It is enough to work out the user's status offline.
type Answer struct {
	Rules          rules.RuleSet `json:"rules"`
	WarningMinutes []int         `json:"warning_minutes"`
	GraceMinutes   int           `json:"grace_minutes"`
	// LogoutAfterGrace ends desktop sessions after the grace period; if not, they only stay
	// locked. Sessions that can't be locked are ended either way.
	LogoutAfterGrace bool `json:"logout_after_grace"`
	// BudgetDay is the budget day MinutesLeft is for, as of ServerTime.
	BudgetDay   string    `json:"budget_day"`
	MinutesLeft int       `json:"minutes_left"`
	ServerTime  time.Time `json:"server_time"`
	// UsedSecondsAtAnswer is what the client had counted on BudgetDay when it made the request
	// the answer is for, and so what the server's MinutesLeft is based on. Time counted since
	// then is what has to come off MinutesLeft.
	UsedSecondsAtAnswer int64 `json:"used_seconds_at_answer"`
	// Grant is the parent's unlock as of the answer; the zero value is none. It keeps working
	// offline until its end.
	Grant rules.Grant `json:"grant,omitzero"`
}

// answerFromProto converts and validates one user's state. UsedSecondsAtAnswer is left for the
// poller, which knows the usage.
func answerFromProto(login *screentimev1.LoginState, serverTime time.Time) (Answer, error) {
	answer := Answer{
		Rules: rules.RuleSet{
			ResetMinute:   int(login.GetResetMinute()),
			BudgetMinutes: intsFromProto(login.GetBudgetMinutes()),
		},
		WarningMinutes:   intsFromProto(login.GetWarningMinutes()),
		GraceMinutes:     int(login.GetGraceMinutes()),
		LogoutAfterGrace: login.GetLogoutAfterGrace(),
		BudgetDay:        login.GetBudgetDay(),
		MinutesLeft:      int(login.GetMinutesLeft()),
		ServerTime:       serverTime,
	}
	if login.GetGrantUntil() != nil {
		answer.Grant = rules.Grant{Until: login.GetGrantUntil().AsTime(), Counts: login.GetGrantCounts()}
	}
	for _, day := range login.GetWindows() {
		answer.Rules.Allowed = append(answer.Rules.Allowed, windowsFromProto(day.GetAllowed()))
		answer.Rules.Denied = append(answer.Rules.Denied, windowsFromProto(day.GetDenied()))
	}
	if err := answer.Rules.Validate(); err != nil {
		return Answer{}, err
	}
	if _, err := time.Parse(time.DateOnly, answer.BudgetDay); err != nil {
		return Answer{}, fmt.Errorf("budget day: %w", err)
	}
	return answer, nil
}

func intsFromProto(values []uint32) []int {
	ints := make([]int, len(values))
	for i, v := range values {
		ints[i] = int(v)
	}
	return ints
}

func windowsFromProto(windows []*screentimev1.TimeWindow) []rules.Window {
	var result []rules.Window
	for _, w := range windows {
		result = append(result, rules.Window{Start: int(w.GetStartMinute()), End: int(w.GetEndMinute())})
	}
	return result
}
