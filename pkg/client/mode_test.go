package client

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
)

const (
	modeTest  = screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST
	modeArmed = screentimev1.EnforcementMode_ENFORCEMENT_MODE_ARMED
)

// savedAndRead writes state to a file and reads it back, as the client does after a restart.
func savedAndRead(t *testing.T, state State) State {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	if err := SaveState(path, state); err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestStateFromBeforeTestModeKeepsEnforcing(t *testing.T) {
	captureLogs(t)
	state := statusState(nil)
	state.Mode = "" // what an older client wrote

	if !savedAndRead(t, state).Enforcing() {
		t.Error("a state file with answers and no mode does not enforce: an upgrade would stop the limits")
	}
}

func TestStateWithoutAnswersAndModeDoesNotEnforce(t *testing.T) {
	captureLogs(t)
	state := newState()
	state.Users[1000] = &UserState{UsedSeconds: map[string]int64{day: 60}}

	if savedAndRead(t, state).Enforcing() {
		t.Error("a fresh client enforces before the server armed it")
	}
}

func TestStateKeepsTheModeTheServerChose(t *testing.T) {
	captureLogs(t)
	state := statusState(nil)
	state.Mode = ModeTest

	got := savedAndRead(t, state)
	if got.Mode != ModeTest || got.Enforcing() {
		t.Errorf("mode %q enforcing %v after a restart, want test and not enforcing", got.Mode, got.Enforcing())
	}
}

func TestForcedTestModeKeepsTheStoredMode(t *testing.T) {
	captureLogs(t)
	c := newCounterTest(t, noon, statusState(nil))
	c.counter.ForceTestMode()

	if c.counter.Enforcing() {
		t.Error("a forced counter enforces")
	}
	if got := c.counter.State().Mode; got != ModeArmed {
		t.Errorf("stored mode %q, want armed: --dry-run must not rewrite what the server chose", got)
	}
}

func TestPollTakesTheServersMode(t *testing.T) {
	p := newPollerTest(t, newState())
	armed := answerOf(1000, loginState(day, 100))
	armed.response.Mode = modeArmed
	testing := answerOf(1000, loginState(day, 100))
	p.script(armed, testing)

	p.mustPoll(t)
	if !p.counter.Enforcing() {
		t.Error("not enforcing after the server armed the computer")
	}
	p.mustPoll(t)
	if p.counter.Enforcing() {
		t.Error("still enforcing after the server went back to test mode")
	}
	for i, want := range []screentimev1.EnforcementMode{modeTest, modeArmed} {
		if got := p.service.requests[i].AppliedMode; got != want {
			t.Errorf("poll %d reported mode %v, want %v: the mode in force, not the one asked for", i, got, want)
		}
	}
}

func TestPollKeepsTheModeWhenTheServerNamesNone(t *testing.T) {
	p := newPollerTest(t, newState())
	p.counter.SetMode(ModeTest)
	unnamed := answerOf(1000, loginState(day, 100))
	unnamed.response.Mode = screentimev1.EnforcementMode_ENFORCEMENT_MODE_UNSPECIFIED
	p.script(unnamed)

	p.mustPoll(t)

	if got := p.counter.State().Mode; got != ModeTest {
		t.Errorf("mode %q after an answer without one, want it kept as test", got)
	}
}

func TestPollTreatsAServerWithoutTestModeAsArmed(t *testing.T) {
	p := newPollerTest(t, newState())
	unnamed := answerOf(1000, loginState(day, 100))
	unnamed.response.Mode = screentimev1.EnforcementMode_ENFORCEMENT_MODE_UNSPECIFIED
	p.script(unnamed)

	p.mustPoll(t)

	if !p.counter.Enforcing() {
		t.Error("not enforcing under a server that has no test mode: it never could")
	}
}

func TestPollReportsTestModeWhileForced(t *testing.T) {
	p := newPollerTest(t, statusState(nil))
	p.counter.ForceTestMode()
	armed := answerOf(1000, loginState(day, 100))
	armed.response.Mode = modeArmed
	p.script(armed)

	p.mustPoll(t)

	if got := p.service.requests[0].AppliedMode; got != modeTest {
		t.Errorf("reported mode %v, want test: the page must not show armed while --dry-run holds it back", got)
	}
	if got := p.counter.State().Mode; got != ModeArmed {
		t.Errorf("stored mode %q, want the server's armed", got)
	}
}

// testModeEnforcer is an enforcer test in test mode with the user out of time.
func testModeEnforcer(t *testing.T) *enforcerTest {
	e := newEnforcerTest(t)
	e.state.state.Mode = ModeTest
	return e
}

func TestEnforcerDoesNothingInTestMode(t *testing.T) {
	e := testModeEnforcer(t)
	e.setLeft(0)
	e.source.set(plasma, sshPty)

	e.elapse(20 * time.Minute) // far past the grace period: nothing is locked, ended or said
	e.wantEvents(
		Event{UID: 1000, Kind: EventLock, Simulated: true, Text: "time used up"},
		Event{UID: 1000, Kind: EventTerminal, Simulated: true, Text: overNotice},
		Event{UID: 1000, Kind: EventNotify, Simulated: true, Text: overNotice},
		Event{UID: 1000, Kind: EventLogout, Simulated: true, Text: "grace period over, time used up"},
		Event{UID: 1000, Kind: EventLogout, Simulated: true, Text: "grace period over, time used up"},
	)
	e.wantCalls()
}

func TestEnforcerDoesNotWarnInTestMode(t *testing.T) {
	e := testModeEnforcer(t)
	e.source.set(plasma)
	e.setLeft(10)

	e.tick()
	e.wantEvents(Event{UID: 1000, Kind: EventNotify, Simulated: true, Text: "10 minutes of screen time left"})
	e.wantCalls()
}

func TestEnforcerIgnoresTheParentsCommandsInTestMode(t *testing.T) {
	e := testModeEnforcer(t)
	e.source.set(plasma, sshPty)
	e.commands = []PendingCommand{
		{UID: 1000, Command: screentimev1.Command_COMMAND_LOCK_NOW},
		{UID: 1000, Command: screentimev1.Command_COMMAND_LOG_OUT_NOW},
	}

	e.tick()
	e.wantEvents(
		Event{UID: 1000, Kind: EventLock, Simulated: true, Text: "Lock now from the parents"},
		Event{UID: 1000, Kind: EventLogout, Simulated: true, Text: "Log out now from the parents"},
		Event{UID: 1000, Kind: EventLogout, Simulated: true, Text: "Log out now from the parents"},
	)
	e.wantCalls()
}

func TestEnforcerMarksAnOutcomeToldInTestMode(t *testing.T) {
	e := testModeEnforcer(t)
	e.source.set(plasma)
	request := Request{ID: "r1", SpanMinutes: 60, State: RequestApproved, GrantedMinutes: 60}
	e.user(1000).Request = &request

	e.tick() // nothing shown, but marked, or it would be tried on every tick
	e.wantEvents(Event{UID: 1000, Kind: EventNotify, Simulated: true, Text: "Your request for 1 hour was approved"})
	e.wantCalls()
	e.wantNotified("1000 r1")
}

// Arming starts a new grace period: the notices of the test run were never shown.
func TestEnforcerStartsActingWhenArmed(t *testing.T) {
	e := testModeEnforcer(t)
	e.setLeft(0)
	e.source.set(plasma)
	e.tick()
	e.wantEvents(
		Event{UID: 1000, Kind: EventLock, Simulated: true, Text: "time used up"},
		Event{UID: 1000, Kind: EventNotify, Simulated: true, Text: overNotice},
	)
	e.wantCalls()

	e.state.state.Mode = ModeArmed
	e.tick()
	e.wantEvents(
		Event{UID: 1000, Kind: EventLock, Text: "time used up"},
		Event{UID: 1000, Kind: EventNotify, Text: overNotice},
	)
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice)
}

func TestLoginCheckOverTheSocketAllowsInTestMode(t *testing.T) {
	state := statusState(map[string]int64{day: usedUpSeconds})
	state.Mode = ModeTest
	c := newCheckTest(t, nil)
	c.check.Socket = startCheckServer(t, state, time.Second)

	got := c.check.Check(t.Context(), "kid")
	if diff := cmp.Diff(Verdict{Allowed: true}, got); diff != "" {
		t.Errorf("socket check (-want +got):\n%s", diff)
	}
}

func TestLoginCheckFallbackAllowsInTestMode(t *testing.T) {
	state := statusState(map[string]int64{day: usedUpSeconds})
	state.Mode = ModeTest
	c := newCheckTest(t, &state, unusableSocket)

	got := c.check.Check(t.Context(), "kid")
	if diff := cmp.Diff(Verdict{Allowed: true, WouldDeny: "budget_used_up", UID: 1000}, got); diff != "" {
		t.Errorf("fallback check (-want +got):\n%s", diff)
	}
}

func TestLoginCheckFallbackStillDeniesWithAStateFileFromBeforeTestMode(t *testing.T) {
	state := statusState(map[string]int64{day: usedUpSeconds})
	state.Mode = ""
	c := newCheckTest(t, &state, unusableSocket)

	c.want(t, "kid", false, "budget_used_up")
}
