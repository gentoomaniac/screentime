package client

import (
	"time"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// StatusReport is the JSON line `status` answers on the socket, for the applet: one user's
// status, the rules it follows and its request. design/applet.md documents the shape, which the
// applet parses, so keep it small and stable.
type StatusReport struct {
	// Managed is false if the server has given no rules; then the user is allowed and nothing else is set.
	Managed bool `json:"managed"`
	Allowed bool `json:"allowed"`
	// Reason says why the user is not allowed, e.g. "budget_used_up".
	Reason      string `json:"reason,omitempty"`
	MinutesLeft int    `json:"minutes_left"`
	// BudgetDay is "YYYY-MM-DD" and UsedMinutes what was counted on it.
	BudgetDay   string `json:"budget_day,omitempty"`
	UsedMinutes int    `json:"used_minutes"`
	// NextChange is RFC 3339, in the server's time zone.
	NextChange string       `json:"next_change,omitempty"`
	Grant      *GrantReport `json:"grant,omitempty"`
	// Rules has the 7 weekdays, 0 for Sunday.
	Rules   *RulesReport   `json:"rules,omitempty"`
	Request *RequestReport `json:"request,omitempty"`
	// Answer is set once the parent has answered the request.
	Answer *AnswerReport `json:"answer,omitempty"`
}

// GrantReport is the active grant: when it ends (RFC 3339) and whether its time counts.
type GrantReport struct {
	Until  string `json:"until"`
	Counts bool   `json:"counts"`
}

type RulesReport struct {
	ResetMinute int         `json:"reset_minute"`
	Days        []DayReport `json:"days"`
}

// DayReport is one weekday: its budget, and the windows in minutes since midnight.
type DayReport struct {
	BudgetMinutes int            `json:"budget_minutes"`
	Allowed       []WindowReport `json:"allowed"`
	Denied        []WindowReport `json:"denied"`
}

type WindowReport struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// RequestReport is the user's latest request; SpanMinutes 0 means the rest of the day.
type RequestReport struct {
	SpanMinutes int    `json:"span_minutes"`
	Note        string `json:"note"`
	Made        string `json:"made"`
	State       string `json:"state"`
}

// AnswerReport is the parent's answer to the request; SpanMinutes is what was granted, 0 for the
// rest of the day.
type AnswerReport struct {
	State       string `json:"state"`
	SpanMinutes int    `json:"span_minutes"`
}

// Report is Status in the shape the applet reads.
func (s State) Report(uid uint32, now time.Time) (StatusReport, error) {
	status, err := s.Status(uid, now)
	if err != nil || !status.Managed {
		return StatusReport{Allowed: true}, err
	}
	user := s.Users[uid]
	location := user.Rules.Location()
	report := StatusReport{
		Managed:     true,
		Allowed:     status.Allowed,
		Reason:      string(status.Reason),
		MinutesLeft: status.MinutesLeft,
		BudgetDay:   status.BudgetDay,
		UsedMinutes: int(user.UsedSeconds[status.BudgetDay] / 60),
		NextChange:  status.NextChange.In(location).Format(time.RFC3339),
		Rules:       &RulesReport{ResetMinute: user.Answer.Rules.ResetMinute},
	}
	if status.GrantActive {
		grant := user.Answer.Grant
		report.Grant = &GrantReport{Until: grant.Until.In(location).Format(time.RFC3339), Counts: grant.Counts}
	}
	for day, budget := range user.Answer.Rules.BudgetMinutes {
		report.Rules.Days = append(report.Rules.Days, DayReport{
			BudgetMinutes: budget,
			Allowed:       windowReports(user.Answer.Rules.Allowed[day]),
			Denied:        windowReports(user.Answer.Rules.Denied[day]),
		})
	}
	if request := user.Request; request != nil {
		report.Request = &RequestReport{
			SpanMinutes: request.SpanMinutes,
			Note:        request.Note,
			Made:        request.Made.In(location).Format(time.RFC3339),
			State:       string(request.State),
		}
		if request.State != RequestPending {
			report.Answer = &AnswerReport{State: string(request.State), SpanMinutes: request.GrantedMinutes}
		}
	}
	return report, nil
}

// windowReports is never nil, so the JSON has [] and not null.
func windowReports(windows []rules.Window) []WindowReport {
	reports := make([]WindowReport, 0, len(windows))
	for _, w := range windows {
		reports = append(reports, WindowReport{Start: w.Start, End: w.End})
	}
	return reports
}
