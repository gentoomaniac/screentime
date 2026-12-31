package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/api/screentime/v1/screentimev1connect"
	"github.com/gentoomaniac/screentime/pkg/rules"
)

// fakeService is the server side of a poll. It fails the test on a poll nobody scripted and on a
// scripted one that never came.
type fakeService struct {
	t *testing.T

	// whileHandling runs in the middle of a poll, as use does during a slow one.
	whileHandling func()

	mu       sync.Mutex
	script   []scriptedPoll
	requests []*screentimev1.PollRequest
	headers  []http.Header
}

type scriptedPoll struct {
	response *screentimev1.PollResponse
	err      error
}

func (f *fakeService) Poll(_ context.Context, req *connect.Request[screentimev1.PollRequest]) (*connect.Response[screentimev1.PollResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req.Msg)
	f.headers = append(f.headers, req.Header())
	if len(f.script) == 0 {
		f.t.Error("unscripted Poll call")
		return nil, connect.NewError(connect.CodeInternal, errors.New("unscripted"))
	}
	next := f.script[0]
	f.script = f.script[1:]
	if f.whileHandling != nil {
		f.whileHandling()
	}
	if next.err != nil {
		return nil, next.err
	}
	return connect.NewResponse(next.response), nil
}

type fakeAdmins map[uint32]bool

func (f fakeAdmins) IsAdmin(_ context.Context, uid uint32) bool { return f[uid] }

type pollerTest struct {
	*counterTest
	service *fakeService
	server  *httptest.Server
	poller  *Poller
}

// newPollerTest starts a TLS server with the fake service and a poller pinned to its
// certificate. Like newCounterTest it fails on any unexpected warning or error log.
func newPollerTest(t *testing.T, state State, expectLogs ...string) *pollerTest {
	t.Helper()
	p := &pollerTest{counterTest: newCounterTest(t, noon, state, expectLogs...)}
	p.service = &fakeService{t: t}
	mux := http.NewServeMux()
	mux.Handle(screentimev1connect.NewClientServiceHandler(p.service))
	p.server = httptest.NewTLSServer(mux)
	t.Cleanup(p.server.Close)
	t.Cleanup(func() {
		if n := len(p.service.script); n > 0 {
			t.Errorf("%d scripted polls never came", n)
		}
	})

	p.usePoller(t, Config{Server: p.server.URL, Token: "secret", Fingerprint: fingerprintOf(p.server.Certificate().Raw), PollInterval: time.Minute})
	return p
}

func (p *pollerTest) usePoller(t *testing.T, config Config) {
	t.Helper()
	httpClient, err := config.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	p.poller = NewPoller(config, httpClient, p.counter, fakeAdmins{1000: true}, testSystemInfo)
}

func (p *pollerTest) script(polls ...scriptedPoll) {
	p.service.script = append(p.service.script, polls...)
}

func (p *pollerTest) poll() error { return p.poller.poll(context.Background()) }

func (p *pollerTest) mustPoll(t *testing.T) {
	t.Helper()
	if err := p.poll(); err != nil {
		t.Fatal(err)
	}
}

func (p *pollerTest) wantRequest(t *testing.T, index int, want ...*screentimev1.LoginReport) {
	t.Helper()
	got := p.service.requests[index]
	if diff := cmp.Diff(&screentimev1.PollRequest{Logins: want, SystemInfo: testSystemInfo, AppliedMode: screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST}, got, protocmp.Transform()); diff != "" {
		t.Errorf("request %d differs (-want +got):\n%s", index, diff)
	}
}

func (p *pollerTest) answer(uid uint32) *Answer {
	user := p.counter.State().Users[uid]
	if user == nil {
		return nil
	}
	return user.Answer
}

// loginState is the answer for a child with 120 minutes every day, reset at 00:00 and no windows.
func loginState(budgetDay string, minutesLeft uint32) *screentimev1.LoginState {
	state := &screentimev1.LoginState{
		BudgetMinutes:  []uint32{120, 120, 120, 120, 120, 120, 120},
		MinutesLeft:    minutesLeft,
		WarningMinutes: []uint32{10, 2},
		GraceMinutes:   10,
		BudgetDay:      budgetDay,
	}
	for range 7 {
		state.Windows = append(state.Windows, &screentimev1.DayWindows{})
	}
	return state
}

func answerOf(uid uint32, state *screentimev1.LoginState) scriptedPoll {
	return scriptedPoll{response: &screentimev1.PollResponse{
		Mode:       screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST,
		TimeZone:   "Europe/Berlin",
		ServerTime: timestamppb.New(noon),
		Logins:     map[uint32]*screentimev1.LoginState{uid: state},
	}}
}

func TestPollStoresAnswer(t *testing.T) {
	p := newPollerTest(t, newState())
	p.setSessions(unlocked(1000))
	p.elapse(10 * time.Minute)
	state := loginState(day, 100)
	state.Windows[2].Allowed = []*screentimev1.TimeWindow{{StartMinute: 540, EndMinute: 1200}}
	state.Windows[2].Denied = []*screentimev1.TimeWindow{{StartMinute: 600, EndMinute: 660}}
	state.LogoutAfterGrace = true
	p.script(answerOf(1000, state))

	p.mustPoll(t)

	p.wantRequest(t, 0, &screentimev1.LoginReport{Uid: 1000, BudgetDay: day, UsedMinutes: 10, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: uint32(noonHour), Minutes: 10}}})
	want := &Answer{
		Rules: rules.RuleSet{
			BudgetMinutes: []int{120, 120, 120, 120, 120, 120, 120},
			Allowed:       [][]rules.Window{nil, nil, {{Start: 540, End: 1200}}, nil, nil, nil, nil},
			Denied:        [][]rules.Window{nil, nil, {{Start: 600, End: 660}}, nil, nil, nil, nil},
		},
		WarningMinutes:      []int{10, 2},
		GraceMinutes:        10,
		LogoutAfterGrace:    true,
		BudgetDay:           day,
		MinutesLeft:         100,
		ServerTime:          noon,
		UsedSecondsAtAnswer: 600,
	}
	if diff := cmp.Diff(want, p.answer(1000)); diff != "" {
		t.Errorf("stored answer differs (-want +got):\n%s", diff)
	}
	if got, want := p.counter.State().Users[1000].Rules, (UserRules{TimeZone: "Europe/Berlin"}); got != want {
		t.Errorf("rules slot %+v, want %+v", got, want)
	}
}

var testSystemInfo = &screentimev1.SystemInfo{Hostname: "kid-laptop", OsName: "Gentoo Linux", ClientVersion: "1.2.3"}

func TestPollSendsSystemInfoInEveryPoll(t *testing.T) {
	p := newPollerTest(t, newState())
	p.script(answerOf(1000, loginState(day, 120)), answerOf(1000, loginState(day, 120)))

	p.mustPoll(t)
	p.mustPoll(t)

	for i, request := range p.service.requests {
		if diff := cmp.Diff(testSystemInfo, request.SystemInfo, protocmp.Transform()); diff != "" {
			t.Errorf("poll %d: system info differs (-want +got):\n%s", i, diff)
		}
	}
}

func TestPollSendsBearerToken(t *testing.T) {
	p := newPollerTest(t, newState())
	p.script(answerOf(1000, loginState(day, 120)))

	p.mustPoll(t)

	if got := p.service.headers[0].Get("Authorization"); got != "Bearer secret" {
		t.Errorf("Authorization %q, want %q", got, "Bearer secret")
	}
}

func TestPollReportsBothBudgetDaysAfterRollover(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{Rules: UserRules{TimeZone: "UTC"}}
	p := newPollerTest(t, state)
	p.clock.wall = time.Date(2026, 12, 29, 23, 58, 0, 0, time.UTC)
	p.setSessions(unlocked(1000))
	p.elapse(4 * time.Minute)
	p.script(answerOf(1000, loginState("2026-12-30", 118)))

	p.mustPoll(t)

	p.wantRequest(t, 0,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 1, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: 23, Minutes: 1}}},
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-30", UsedMinutes: 2, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: 0, Minutes: 2}}},
	)
}

func TestPollErrorKeepsOldState(t *testing.T) {
	p := newPollerTest(t, newState())
	p.script(answerOf(1000, loginState(day, 100)), scriptedPoll{err: connect.NewError(connect.CodeUnavailable, errors.New("lost"))})
	p.mustPoll(t)
	before := p.counter.State()

	if err := p.poll(); err == nil {
		t.Fatal("lost answer gave no error")
	}

	if diff := cmp.Diff(before, p.counter.State()); diff != "" {
		t.Errorf("state changed (-before +after):\n%s", diff)
	}
}

func TestPollAfterOutageReportsLatestTotals(t *testing.T) {
	p := newPollerTest(t, newState())
	p.setSessions(unlocked(1000))
	p.elapse(5 * time.Minute)
	p.script(scriptedPoll{err: connect.NewError(connect.CodeUnavailable, errors.New("down"))}, answerOf(1000, loginState(day, 100)))
	if err := p.poll(); err == nil {
		t.Fatal("outage gave no error")
	}
	p.elapse(7 * time.Minute)

	p.mustPoll(t)

	p.wantRequest(t, 0, &screentimev1.LoginReport{Uid: 1000, BudgetDay: day, UsedMinutes: 5, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: uint32(noonHour), Minutes: 5}}})
	p.wantRequest(t, 1, &screentimev1.LoginReport{Uid: 1000, BudgetDay: day, UsedMinutes: 12, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: uint32(noonHour), Minutes: 12}}})
}

func TestPollRefusesWrongFingerprint(t *testing.T) {
	p := newPollerTest(t, newState())
	config := Config{Server: p.server.URL, Token: "secret", Fingerprint: fingerprintOf([]byte("other")), PollInterval: time.Minute}
	p.usePoller(t, config)

	if err := p.poll(); err == nil {
		t.Error("poll succeeded against a certificate with another fingerprint")
	}
	if n := len(p.service.requests); n != 0 {
		t.Errorf("%d requests reached the service", n)
	}
}

func TestPollWithoutFingerprintNeedsTrustedCertificate(t *testing.T) {
	p := newPollerTest(t, newState())
	p.usePoller(t, Config{Server: p.server.URL, Token: "secret", PollInterval: time.Minute})

	if err := p.poll(); err == nil {
		t.Error("poll succeeded against a certificate no CA signed")
	}
	if n := len(p.service.requests); n != 0 {
		t.Errorf("%d requests reached the service", n)
	}
}

func TestPollKeepsOldAnswerWhenNewOneIsInvalid(t *testing.T) {
	p := newPollerTest(t, newState(), "invalid rules in the answer, keeping the old ones")
	invalid := loginState(day, 50)
	invalid.BudgetMinutes = []uint32{1, 2, 3}
	p.script(answerOf(1000, loginState(day, 100)), answerOf(1000, invalid))
	p.mustPoll(t)
	before := p.answer(1000)

	p.mustPoll(t)

	if diff := cmp.Diff(before, p.answer(1000)); diff != "" {
		t.Errorf("answer changed (-before +after):\n%s", diff)
	}
}

func TestPollIgnoresAnswerWithUnknownTimeZone(t *testing.T) {
	p := newPollerTest(t, newState(), "answer has an unknown time zone, ignoring it")
	answer := answerOf(1000, loginState(day, 100))
	answer.response.TimeZone = "Mars/Olympus"
	p.script(answer)

	p.mustPoll(t)

	if p.answer(1000) != nil {
		t.Error("answer with an unknown time zone was stored")
	}
}

func TestPollMarksDroppedUserUnmanaged(t *testing.T) {
	p := newPollerTest(t, newState())
	p.setSessions(unlocked(1000), unlocked(1001))
	p.elapse(time.Minute)
	both := answerOf(1000, loginState(day, 100))
	both.response.Logins[1001] = loginState(day, 100)
	p.script(both, answerOf(1001, loginState(day, 90)), both)

	p.mustPoll(t)
	p.mustPoll(t)
	if p.answer(1000) != nil || p.answer(1001) == nil {
		t.Errorf("after 1000 was dropped: answers %v and %v, want none for 1000 and one for 1001", p.answer(1000), p.answer(1001))
	}

	p.mustPoll(t)
	if p.answer(1000) == nil {
		t.Error("user named again is still unmanaged")
	}
}

func TestPollQueuesCommands(t *testing.T) {
	p := newPollerTest(t, newState(), "invalid rules in the answer, keeping the old ones")
	state := loginState(day, 100)
	state.PendingCommands = []screentimev1.Command{screentimev1.Command_COMMAND_LOCK_NOW, screentimev1.Command_COMMAND_UNSPECIFIED}
	invalid := loginState(day, 100)
	invalid.BudgetMinutes = nil
	invalid.PendingCommands = []screentimev1.Command{screentimev1.Command_COMMAND_LOG_OUT_NOW}
	answer := answerOf(1000, state)
	answer.response.Logins[1001] = invalid
	p.script(answer)

	p.mustPoll(t)

	want := []PendingCommand{{UID: 1000, Command: screentimev1.Command_COMMAND_LOCK_NOW}, {UID: 1001, Command: screentimev1.Command_COMMAND_LOG_OUT_NOW}}
	got := p.poller.TakeCommands()
	if diff := cmp.Diff(want, got, cmpopts.SortSlices(func(a, b PendingCommand) bool { return a.UID < b.UID })); diff != "" {
		t.Errorf("commands differ (-want +got):\n%s", diff)
	}
	if again := p.poller.TakeCommands(); len(again) != 0 {
		t.Errorf("commands %v taken twice", again)
	}
}

func TestPollDeductsUseCountedDuringTheCall(t *testing.T) {
	p := newPollerTest(t, newState())
	p.setSessions(unlocked(1000))
	p.elapse(10 * time.Minute)
	p.script(answerOf(1000, loginState(day, 100))) // as of the 10 minutes reported
	p.service.whileHandling = func() { p.elapse(5 * time.Minute) }

	p.mustPoll(t)

	got, err := p.counter.Status(1000, p.clock.wall)
	if err != nil {
		t.Fatal(err)
	}
	if got.MinutesLeft != 95 {
		t.Errorf("minutes left %d, want 95: the 5 minutes counted during the poll are not in the answer", got.MinutesLeft)
	}
}

func TestPollAndLogWarnsOnlyWhenAnOutageStarts(t *testing.T) {
	p := newPollerTest(t, newState(), "poll failed, going on with the last answer", "poll failed, going on with the last answer")
	down := scriptedPoll{err: connect.NewError(connect.CodeUnavailable, errors.New("down"))}
	p.script(down, down, down, answerOf(1000, loginState(day, 100)), down)
	ctx := context.Background()

	p.poller.pollAndLog(ctx) // starts the outage: warning
	p.poller.pollAndLog(ctx) // goes on: debug
	p.poller.pollAndLog(ctx) // goes on: debug
	p.poller.pollAndLog(ctx) // recovery: info
	p.poller.pollAndLog(ctx) // a new outage: warning
}

func TestPollReportsOvertimeMinutesPerBudgetDay(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{
		UsedSeconds:     map[string]int64{"2026-12-28": 3600, day: 1800},
		OvertimeSeconds: map[string]int64{"2026-12-28": 959, day: 120},
	}
	p := newPollerTest(t, state)
	p.script(answerOf(1000, loginState(day, 90)))

	p.mustPoll(t)

	p.wantRequest(t, 0,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-28", UsedMinutes: 60, OvertimeMinutes: 15, IsAdmin: true},
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: day, UsedMinutes: 30, OvertimeMinutes: 2, IsAdmin: true},
	)
}

func TestPollReportsWholeMinutesPerHourOfBothDays(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{
		UsedSeconds: map[string]int64{"2026-12-28": 3600, day: 1800},
		HourSeconds: map[string][24]int64{
			"2026-12-28": {22: 3599, 23: 59},
			day:          {0: 60, 7: 119, 8: 0},
		},
	}
	p := newPollerTest(t, state)
	p.script(answerOf(1000, loginState(day, 90)))

	p.mustPoll(t)

	p.wantRequest(t, 0,
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-28", UsedMinutes: 60, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: 22, Minutes: 59}}},
		&screentimev1.LoginReport{Uid: 1000, BudgetDay: day, UsedMinutes: 30, IsAdmin: true, Hours: []*screentimev1.HourUsage{{Hour: 0, Minutes: 1}, {Hour: 7, Minutes: 1}}},
	)
}
