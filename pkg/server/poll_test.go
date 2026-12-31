package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/api/screentime/v1/screentimev1connect"
	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// env is a server with an in-memory database and a clock the test sets. Every test starts on
// Tuesday 2026-12-29 12:00 UTC with child Anna (120 minutes a day, reset at 00:00, no windows)
// and two computers.
type env struct {
	t      *testing.T
	store  *store.Store
	client screentimev1connect.ClientServiceClient
	now    time.Time

	anna   store.Child
	tokens map[string]string // computer name to token
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	e := &env{t: t, store: db, now: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC), tokens: map[string]string{}}
	service := &ClientService{Store: db, Location: time.UTC, Now: func() time.Time { return e.now }, Pusher: newTestPusher(t, db)}
	mux := http.NewServeMux()
	mux.Handle(screentimev1connect.NewClientServiceHandler(service))
	httpServer := httptest.NewServer(mux)
	t.Cleanup(httpServer.Close)
	e.client = screentimev1connect.NewClientServiceClient(httpServer.Client(), httpServer.URL)

	e.inTx(func(tx *store.Tx) error {
		var err error
		e.anna, err = tx.AddChild("Anna")
		return err
	})
	e.addComputer("desktop")
	e.addComputer("laptop")
	return e
}

func (e *env) inTx(fn func(*store.Tx) error) {
	e.t.Helper()
	if err := e.store.InTx(context.Background(), fn); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) addComputer(name string) {
	e.t.Helper()
	e.inTx(func(tx *store.Tx) error {
		_, token, err := tx.AddComputer(name)
		e.tokens[name] = token
		return err
	})
}

func (e *env) link(computer string, uid uint32, ownBudget []int) {
	e.t.Helper()
	e.inTx(func(tx *store.Tx) error {
		_, err := tx.LinkLogin("Anna", computer, uid, ownBudget)
		return err
	})
}

func (e *env) updateAnna(change func(*store.Child)) {
	e.t.Helper()
	change(&e.anna)
	e.inTx(func(tx *store.Tx) error { return tx.UpdateChild(e.anna) })
}

func (e *env) call(computer string, logins ...*screentimev1.LoginReport) (*screentimev1.PollResponse, error) {
	return e.callWithInfo(computer, nil, logins...)
}

func (e *env) callWithInfo(computer string, info *screentimev1.SystemInfo, logins ...*screentimev1.LoginReport) (*screentimev1.PollResponse, error) {
	return e.callRequest(computer, &screentimev1.PollRequest{Logins: logins, SystemInfo: info})
}

func (e *env) callRequest(computer string, poll *screentimev1.PollRequest) (*screentimev1.PollResponse, error) {
	request := connect.NewRequest(poll)
	if token, ok := e.tokens[computer]; ok {
		request.Header().Set("Authorization", "Bearer "+token)
	}
	response, err := e.client.Poll(context.Background(), request)
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (e *env) poll(computer string, logins ...*screentimev1.LoginReport) *screentimev1.PollResponse {
	e.t.Helper()
	response, err := e.call(computer, logins...)
	if err != nil {
		e.t.Fatalf("Poll(%s): %v", computer, err)
	}
	return response
}

// wantResponse is the whole answer for the given logins at the env's current time, from a
// computer in test mode, as every computer the env adds is.
func (e *env) wantResponse(logins map[uint32]*screentimev1.LoginState) *screentimev1.PollResponse {
	return &screentimev1.PollResponse{TimeZone: "UTC", ServerTime: timestamppb.New(e.now), Logins: logins, Mode: screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST}
}

// state is the answer for a default child (120 minutes every day, no windows) with the given
// budget day and minutes left; change adjusts it further.
func state(budgetDay string, minutesLeft uint32, change ...func(*screentimev1.LoginState)) *screentimev1.LoginState {
	s := &screentimev1.LoginState{
		BudgetMinutes:  []uint32{120, 120, 120, 120, 120, 120, 120},
		Windows:        []*screentimev1.DayWindows{{}, {}, {}, {}, {}, {}, {}},
		BudgetDay:      budgetDay,
		MinutesLeft:    minutesLeft,
		WarningMinutes: []uint32{10, 2},
		GraceMinutes:   10,
	}
	for _, f := range change {
		f(s)
	}
	return s
}

func report(uid uint32, budgetDay string, usedMinutes uint32) *screentimev1.LoginReport {
	return &screentimev1.LoginReport{Uid: uid, BudgetDay: budgetDay, UsedMinutes: usedMinutes}
}

func assertResponse(t *testing.T, got, want *screentimev1.PollResponse) {
	t.Helper()
	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("response mismatch (-want +got):\n%s", diff)
	}
}

func TestPollRefusesMissingOrUnknownToken(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)

	for name, authorization := range map[string]string{
		"missing":     "",
		"unknown":     "Bearer nope",
		"not bearer":  "Basic " + e.tokens["desktop"],
		"empty token": "Bearer ",
	} {
		t.Run(name, func(t *testing.T) {
			request := connect.NewRequest(&screentimev1.PollRequest{Logins: []*screentimev1.LoginReport{report(1000, "2026-12-29", 50)}})
			if authorization != "" {
				request.Header().Set("Authorization", authorization)
			}

			_, err := e.client.Poll(context.Background(), request)

			if code := connect.CodeOf(err); code != connect.CodeUnauthenticated {
				t.Errorf("code = %v (err %v), want %v", code, err, connect.CodeUnauthenticated)
			}
		})
	}

	// None of the refused polls may have stored the report.
	got := e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120)}))
}

func TestPollAnswersLoginWithoutReport(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)

	got := e.poll("desktop")

	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120)}))
}

func TestPollIgnoresUnknownUid(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("laptop", 1001, nil)

	// 1001 is linked, but on the laptop, not on the desktop that reports it.
	got := e.poll("desktop", report(999, "2026-12-29", 50), report(1001, "2026-12-29", 40))

	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120)}))
	got = e.poll("laptop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1001: state("2026-12-29", 120)}))
}

func TestPollKeepsTheLargerTotal(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)

	for _, step := range []struct {
		reported uint32
		wantLeft uint32
	}{
		{30, 90},
		{20, 90}, // a late, older report
		{40, 80},
	} {
		got := e.poll("desktop", report(1000, "2026-12-29", step.reported))
		assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", step.wantLeft)}))
	}
}

func TestPollStoresAdminFlagAndLastSeen(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("desktop", 1001, nil)

	e.poll("desktop", &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 1, IsAdmin: true})

	e.inTx(func(tx *store.Tx) error {
		logins, err := tx.Logins()
		if err != nil {
			return err
		}
		if len(logins) != 2 {
			t.Fatalf("got %d logins, want 2", len(logins))
		}
		if !logins[0].IsAdmin || !logins[0].LastSeen.Equal(e.now) {
			t.Errorf("reported login = admin %v, last seen %v; want admin, %v", logins[0].IsAdmin, logins[0].LastSeen, e.now)
		}
		if logins[1].IsAdmin || !logins[1].LastSeen.IsZero() {
			t.Errorf("login without a report = admin %v, last seen %v; want neither", logins[1].IsAdmin, logins[1].LastSeen)
		}
		return nil
	})
}

func TestPollRefusesMalformedBudgetDay(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)

	_, err := e.call("desktop", report(1000, "29.12.2026", 10))

	if code := connect.CodeOf(err); code != connect.CodeInvalidArgument {
		t.Errorf("code = %v (err %v), want %v", code, err, connect.CodeInvalidArgument)
	}
	got := e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120)}))
}

func TestPollStoresNothingFromARequestWithAMalformedBudgetDay(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)

	_, err := e.call("desktop", report(1000, "2026-12-29", 50), report(1000, "tomorrow", 10))

	if code := connect.CodeOf(err); code != connect.CodeInvalidArgument {
		t.Errorf("code = %v (err %v), want %v", code, err, connect.CodeInvalidArgument)
	}
	got := e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120)}))
}

func TestPollRefusesRulesThatDoNotFitTheProtocol(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.updateAnna(func(c *store.Child) { c.WarningMinutes = []int{-1} })

	_, err := e.call("desktop")

	if code := connect.CodeOf(err); code != connect.CodeInternal {
		t.Errorf("code = %v (err %v), want %v", code, err, connect.CodeInternal)
	}
}

func TestPollSumsTheSharedBudgetOverComputers(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("laptop", 1001, nil)

	e.poll("desktop", report(1000, "2026-12-29", 30))
	got := e.poll("laptop", report(1001, "2026-12-29", 20))

	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1001: state("2026-12-29", 70)}))
	got = e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 70)}))
}

func TestPollKeepsAnOwnBudgetApart(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("laptop", 1001, []int{60, 60, 60, 60, 60, 60, 60})
	ownState := func(left uint32) *screentimev1.LoginState {
		return state("2026-12-29", left, func(s *screentimev1.LoginState) {
			s.BudgetMinutes = []uint32{60, 60, 60, 60, 60, 60, 60}
		})
	}

	e.poll("desktop", report(1000, "2026-12-29", 30))
	got := e.poll("laptop", report(1001, "2026-12-29", 10))

	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1001: ownState(50)}))
	got = e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 90)}))
}

func TestPollAddsExtraMinutesToTheSharedBudgetOnly(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("laptop", 1001, []int{60, 60, 60, 60, 60, 60, 60})
	e.inTx(func(tx *store.Tx) error {
		if err := tx.AddExtraMinutes(e.anna.ID, "2026-12-29", 10); err != nil {
			return err
		}
		if err := tx.AddExtraMinutes(e.anna.ID, "2026-12-29", 5); err != nil {
			return err
		}
		return tx.AddExtraMinutes(e.anna.ID, "2026-12-28", 99) // another day
	})

	got := e.poll("desktop", report(1000, "2026-12-29", 30))
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 105)}))

	got = e.poll("laptop", report(1001, "2026-12-29", 10))
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1001: state("2026-12-29", 50, func(s *screentimev1.LoginState) {
		s.BudgetMinutes = []uint32{60, 60, 60, 60, 60, 60, 60}
	})}))
}

func TestPollBudgetDayStartsAtTheResetMinute(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.updateAnna(func(c *store.Child) {
		c.Rules.ResetMinute = 4 * 60
		c.Rules.BudgetMinutes = []int{120, 100, 120, 120, 120, 120, 120} // Monday has 100
	})
	byReset := func(s *screentimev1.LoginState) {
		s.ResetMinute = 240
		s.BudgetMinutes = []uint32{120, 100, 120, 120, 120, 120, 120}
	}
	e.now = time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC) // Tuesday 01:00 is still Monday's budget day

	got := e.poll("desktop", report(1000, "2026-12-28", 30), report(1000, "2026-12-29", 90))

	// The 90 minutes reported for the day that starts at 04:00 do not count yet.
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-28", 70, byReset)}))

	e.now = time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC)
	got = e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 30, byReset)}))
}

func TestPollGivesTheRulesWindowsAndWarnings(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.updateAnna(func(c *store.Child) {
		c.Rules.Allowed[2] = []rules.Window{{Start: 900, End: 1080}}
		c.Rules.Denied[2] = []rules.Window{{Start: 960, End: 990}, {Start: 1020, End: 1030}}
		c.WarningMinutes = []int{15, 5, 1}
		c.GraceMinutes = 3
		c.LogoutAfterGrace = true
	})

	got := e.poll("desktop")

	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120, func(s *screentimev1.LoginState) {
		s.Windows[2] = &screentimev1.DayWindows{
			Allowed: []*screentimev1.TimeWindow{{StartMinute: 900, EndMinute: 1080}},
			Denied:  []*screentimev1.TimeWindow{{StartMinute: 960, EndMinute: 990}, {StartMinute: 1020, EndMinute: 1030}},
		}
		s.WarningMinutes = []uint32{15, 5, 1}
		s.GraceMinutes = 3
		s.LogoutAfterGrace = true
	})}))
}

func TestPollHandsOutCommandsOnce(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("laptop", 1001, nil)
	e.inTx(func(tx *store.Tx) error {
		if err := tx.AddCommand(e.anna.ID, screentimev1.Command_COMMAND_LOCK_NOW); err != nil {
			return err
		}
		return tx.AddCommand(e.anna.ID, screentimev1.Command_COMMAND_LOG_OUT_NOW)
	})
	withCommands := func(s *screentimev1.LoginState) {
		s.PendingCommands = []screentimev1.Command{screentimev1.Command_COMMAND_LOCK_NOW, screentimev1.Command_COMMAND_LOG_OUT_NOW}
	}

	got := e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120, withCommands)}))

	got = e.poll("desktop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120)}))

	got = e.poll("laptop")
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1001: state("2026-12-29", 120, withCommands)}))
}

func TestPollKeepsCommandsOfAnotherChild(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	var ben store.Child
	e.inTx(func(tx *store.Tx) error {
		var err error
		ben, err = tx.AddChild("Ben")
		if err != nil {
			return err
		}
		_, err = tx.LinkLogin("Ben", "desktop", 1001, nil)
		if err != nil {
			return err
		}
		return tx.AddCommand(ben.ID, screentimev1.Command_COMMAND_LOG_OUT_NOW)
	})

	got := e.poll("desktop")

	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{
		1000: state("2026-12-29", 120),
		1001: state("2026-12-29", 120, func(s *screentimev1.LoginState) {
			s.PendingCommands = []screentimev1.Command{screentimev1.Command_COMMAND_LOG_OUT_NOW}
		}),
	}))
}

func TestZoneName(t *testing.T) {
	for name, test := range map[string]struct{ tz, target, want string }{
		"TZ wins":           {"Europe/Paris", "../usr/share/zoneinfo/Europe/Berlin", "Europe/Paris"},
		"TZ with colon":     {":Europe/Paris", "", "Europe/Paris"},
		"localtime link":    {"", "../usr/share/zoneinfo/Europe/Berlin", "Europe/Berlin"},
		"absolute link":     {"", "/usr/share/zoneinfo/America/Argentina/Buenos_Aires", "America/Argentina/Buenos_Aires"},
		"link without zone": {"", "/etc/some-file", ""},
		"nothing":           {"", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := zoneName(test.tz, test.target); got != test.want {
				t.Errorf("zoneName(%q, %q) = %q, want %q", test.tz, test.target, got, test.want)
			}
		})
	}
}

func TestLoadLocationNamed(t *testing.T) {
	location, err := LoadLocation("Europe/Berlin")
	if err != nil || location.String() != "Europe/Berlin" {
		t.Errorf("LoadLocation(Europe/Berlin) = %v, %v", location, err)
	}
	if _, err := LoadLocation("Mars/Olympus"); err == nil {
		t.Error("LoadLocation accepted an unknown zone")
	}
}

func TestPollStoresOvertimeAndNeverLowersIt(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("laptop", 1001, nil)

	e.poll("desktop", &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 30, OvertimeMinutes: 5})
	e.poll("desktop", &screentimev1.LoginReport{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 31, OvertimeMinutes: 3})
	e.poll("laptop",
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-28", UsedMinutes: 20, OvertimeMinutes: 4},
		&screentimev1.LoginReport{Uid: 1001, BudgetDay: "2026-12-29", UsedMinutes: 20, OvertimeMinutes: 2})

	e.inTx(func(tx *store.Tx) error {
		got, err := tx.OvertimeMinutes(e.anna.ID, "2026-12-01", "2026-12-31")
		if err != nil {
			return err
		}
		if diff := cmp.Diff(map[string]int{"2026-12-28": 4, "2026-12-29": 7}, got); diff != "" {
			t.Errorf("overtime differs (-want +got):\n%s", diff)
		}
		return nil
	})
}

func (e *env) hourMinutes(uid uint32, budgetDay string) map[int]int {
	e.t.Helper()
	var hours map[int]int
	e.inTx(func(tx *store.Tx) error {
		logins, err := tx.Logins()
		if err != nil {
			return err
		}
		for _, login := range logins {
			if login.UID == uid {
				hours, err = tx.HourMinutes(login.ID, budgetDay)
				return err
			}
		}
		e.t.Fatalf("no login with uid %d", uid)
		return nil
	})
	return hours
}

func TestPollStoresHoursAndKeepsTheLarger(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)

	withHours := func(hours ...*screentimev1.HourUsage) *screentimev1.LoginReport {
		r := report(1000, "2026-12-29", 50)
		r.Hours = hours
		return r
	}
	e.poll("desktop", withHours(&screentimev1.HourUsage{Hour: 9, Minutes: 30}, &screentimev1.HourUsage{Hour: 10, Minutes: 20}))
	e.poll("desktop", withHours(&screentimev1.HourUsage{Hour: 9, Minutes: 25}, &screentimev1.HourUsage{Hour: 10, Minutes: 21}))

	if diff := cmp.Diff(map[int]int{9: 30, 10: 21}, e.hourMinutes(1000, "2026-12-29")); diff != "" {
		t.Errorf("hours differ (-want +got):\n%s", diff)
	}
}

func TestPollNeverFailsOnHourlyData(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	r := report(1000, "2026-12-29", 50)
	r.Hours = []*screentimev1.HourUsage{{Hour: 2, Minutes: 120}, {Hour: 3, Minutes: 7}, {Hour: 24, Minutes: 1}, {Hour: 9, Minutes: 1 << 31}}

	got := e.poll("desktop", r)

	// The totals are stored and answered; the hours are cut to 60 minutes or dropped.
	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 70)}))
	if diff := cmp.Diff(map[int]int{2: 60, 3: 7, 9: 60}, e.hourMinutes(1000, "2026-12-29")); diff != "" {
		t.Errorf("hours differ (-want +got):\n%s", diff)
	}
}

func TestPollWithStatisticsOffStoresTheTotalsButNoHours(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.inTx(func(tx *store.Tx) error { return tx.SetStatistics(e.anna.ID, false) })
	r := report(1000, "2026-12-29", 50)
	r.Hours = []*screentimev1.HourUsage{{Hour: 9, Minutes: 30}}

	got := e.poll("desktop", r)

	assertResponse(t, got, e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 70)}))
	if hours := e.hourMinutes(1000, "2026-12-29"); len(hours) != 0 {
		t.Errorf("hours = %v, want none while statistics are off", hours)
	}
}

func TestPollKeepsTheStatisticsSettingPerChildAcrossTheLoginsOfAPoll(t *testing.T) {
	e := newEnv(t)
	e.inTx(func(tx *store.Tx) error {
		if _, err := tx.AddChild("Ben"); err != nil {
			return err
		}
		for _, uid := range []uint32{1000, 1002} {
			if _, err := tx.LinkLogin("Anna", "desktop", uid, nil); err != nil {
				return err
			}
		}
		_, err := tx.LinkLogin("Ben", "desktop", 1001, nil)
		return err
	})
	e.inTx(func(tx *store.Tx) error { return tx.SetStatistics(e.anna.ID, false) })
	withHours := func(uid uint32) *screentimev1.LoginReport {
		r := report(uid, "2026-12-29", 10)
		r.Hours = []*screentimev1.HourUsage{{Hour: 9, Minutes: 10}}
		return r
	}

	e.poll("desktop", withHours(1000), withHours(1001), withHours(1002))

	for uid, want := range map[uint32]map[int]int{1000: {}, 1001: {9: 10}, 1002: {}} {
		if diff := cmp.Diff(want, e.hourMinutes(uid, "2026-12-29")); diff != "" {
			t.Errorf("hours of uid %d (-want +got):\n%s", uid, diff)
		}
	}
}
