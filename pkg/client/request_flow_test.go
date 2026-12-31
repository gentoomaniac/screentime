package client

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
)

func openRequest(id string, spanMinutes int) Request {
	return Request{ID: id, SpanMinutes: spanMinutes, Note: "homework", Made: noon, State: RequestPending}
}

func answerWith(id string, state screentimev1.RequestState, grantedMinutes uint32) scriptedPoll {
	login := loginState(day, 100)
	login.RequestAnswer = &screentimev1.RequestAnswer{Id: id, State: state, GrantedMinutes: grantedMinutes}
	return answerOf(1000, login)
}

func (p *pollerTest) request() *Request { return p.counter.State().Users[1000].Request }

func TestPollReportsThePendingRequestOnTheNewestDay(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{Rules: UserRules{TimeZone: "UTC"}}
	p := newPollerTest(t, state)
	p.clock.wall = time.Date(2026, 12, 29, 23, 58, 0, 0, time.UTC)
	p.setSessions(unlocked(1000))
	p.elapse(4 * time.Minute)
	p.counter.SetRequest(1000, openRequest("r1", 60))
	p.script(answerOf(1000, loginState("2026-12-30", 118)))

	p.mustPoll(t)

	p.wantRequest(t, 0,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 1, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: 23, Minutes: 1}}},
		&screentimev1.LoginReport{
			Uid: 1000, BudgetDay: "2026-12-30", UsedMinutes: 2, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: 0, Minutes: 2}},
			OpenRequest: &screentimev1.TimeRequest{Id: "r1", SpanMinutes: 60, Note: "homework", Made: timestamppb.New(noon)},
		},
	)
}

func TestPollGoesOnReportingTheRequestUntilItIsAnswered(t *testing.T) {
	p := newPollerTest(t, newState())
	p.setSessions(unlocked(1000))
	p.elapse(10 * time.Minute)
	p.counter.SetRequest(1000, openRequest("r1", 60))
	pending := loginState(day, 100)
	pending.RequestAnswer = &screentimev1.RequestAnswer{Id: "r1", State: screentimev1.RequestState_REQUEST_STATE_PENDING}
	p.script(answerOf(1000, pending), answerWith("r1", screentimev1.RequestState_REQUEST_STATE_APPROVED, 45), answerOf(1000, loginState(day, 100)))

	p.mustPoll(t)
	if got := p.request(); got.State != RequestPending {
		t.Errorf("after a pending answer: %+v, want it still pending", got)
	}
	p.mustPoll(t)
	want := openRequest("r1", 60)
	want.State, want.GrantedMinutes = RequestApproved, 45
	if diff := cmp.Diff(&want, p.request()); diff != "" {
		t.Errorf("request after the approval (-want +got):\n%s", diff)
	}
	p.mustPoll(t)

	// An answered request is not reported again.
	for i, wantOpen := range []bool{true, true, false} {
		if got := p.service.requests[i].Logins[0].OpenRequest != nil; got != wantOpen {
			t.Errorf("poll %d reported the request: %v, want %v", i, got, wantOpen)
		}
	}
}

func TestPollReportsARequestOfAUserWithNoCountedTime(t *testing.T) {
	state := statusState(nil)
	state.Users[1000].UsedSeconds = map[string]int64{}
	state.Mode = ModeTest
	p := newPollerTest(t, state)
	p.counter.SetRequest(1000, openRequest("r1", 15))
	p.script(answerOf(1000, loginState(day, 120)))

	p.mustPoll(t)

	p.wantRequest(t, 0, &screentimev1.LoginReport{
		Uid: 1000, BudgetDay: day, IsAdmin: true,
		OpenRequest: &screentimev1.TimeRequest{Id: "r1", SpanMinutes: 15, Note: "homework", Made: timestamppb.New(noon)},
	})
}

func TestPollIgnoresAnswersToOtherRequests(t *testing.T) {
	for name, answer := range map[string]scriptedPoll{
		"another id":         answerWith("other", screentimev1.RequestState_REQUEST_STATE_APPROVED, 15),
		"no state":           answerWith("r1", screentimev1.RequestState_REQUEST_STATE_UNSPECIFIED, 0),
		"no answer at all":   answerOf(1000, loginState(day, 100)),
		"another user's one": answerOf(1001, loginState(day, 100)),
	} {
		t.Run(name, func(t *testing.T) {
			p := newPollerTest(t, newState())
			p.counter.SetRequest(1000, openRequest("r1", 60))
			p.script(answer)

			p.mustPoll(t)

			want := openRequest("r1", 60)
			if diff := cmp.Diff(&want, p.request()); diff != "" {
				t.Errorf("request (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCounterAnswersARequestOnce(t *testing.T) {
	c := newCounterTest(t, noon, newState())
	c.counter.SetRequest(1000, openRequest("r1", 60))

	c.counter.AnswerRequest(1000, "r1", RequestDenied, 0)
	c.counter.AnswerRequest(1000, "r1", RequestApproved, 60) // the first answer stands
	c.counter.AnswerRequest(1001, "r1", RequestApproved, 60) // nobody's request

	want := openRequest("r1", 60)
	want.State = RequestDenied
	if diff := cmp.Diff(&want, c.counter.State().Users[1000].Request); diff != "" {
		t.Errorf("request (-want +got):\n%s", diff)
	}
	if _, found := c.counter.State().Users[1001]; found {
		t.Error("answering a request of nobody made a user")
	}
}

func TestOutcomeMessages(t *testing.T) {
	for name, tc := range map[string]struct {
		request Request
		want    string
	}{
		"approved":              {Request{SpanMinutes: 60, State: RequestApproved, GrantedMinutes: 60}, "Your request for 1 hour was approved"},
		"approved, rest of day": {Request{SpanMinutes: 0, State: RequestApproved, GrantedMinutes: 0}, "Your request for the rest of the day was approved"},
		"approved for less":     {Request{SpanMinutes: 120, State: RequestApproved, GrantedMinutes: 30}, "Your request for 2 hours was approved for 30 min"},
		"approved for the day":  {Request{SpanMinutes: 15, State: RequestApproved, GrantedMinutes: 0}, "Your request for 15 min was approved for the rest of the day"},
		"denied":                {Request{SpanMinutes: 180, State: RequestDenied}, "Your request for 3 hours was not approved"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.request.outcomeMessage(); got != tc.want {
				t.Errorf("message %q, want %q", got, tc.want)
			}
		})
	}
}

func (e *enforcerTest) wantNotified(want ...string) {
	e.t.Helper()
	got := e.state.notified
	e.state.notified = nil
	if diff := cmp.Diff(want, got); diff != "" {
		e.t.Errorf("requests marked as told (-want +got):\n%s", diff)
	}
}

func TestEnforcerTellsTheOutcomeOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		request Request
		want    string
	}{
		"approved": {Request{ID: "r1", SpanMinutes: 60, State: RequestApproved, GrantedMinutes: 60}, "Your request for 1 hour was approved"},
		"denied":   {Request{ID: "r1", SpanMinutes: 60, State: RequestDenied}, "Your request for 1 hour was not approved"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnforcerTest(t)
			e.source.set(plasma)
			request := tc.request
			e.user(1000).Request = &request

			e.tick()
			e.wantCalls("notify 1000 critical=false ask=false: " + tc.want)
			e.wantNotified("1000 r1")

			// The state keeps the request, now marked; the second tick must stay quiet.
			request.Notified = true
			e.tick()
			e.wantCalls()
			e.wantNotified()
		})
	}
}

func TestEnforcerTellsNothingWhileThePendingOrUnseen(t *testing.T) {
	e := newEnforcerTest(t)
	pending := openRequest("r1", 60)
	e.user(1000).Request = &pending
	e.source.set(plasma)
	e.tick()
	e.wantCalls()

	// Answered while nobody is logged in: told at the next login.
	answered := openRequest("r2", 30)
	answered.State = RequestApproved
	answered.GrantedMinutes = 30
	e.user(1000).Request = &answered
	e.source.set()
	e.tick()
	e.wantCalls()
	e.wantNotified()

	e.source.set(plasma)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=false: Your request for 30 min was approved")
	e.wantNotified("1000 r2")
}
