package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
)

// fakeActions records what the enforcer does, as text. Calls the test did not expect with
// wantCalls fail it when it ends.
type fakeActions struct {
	calls     []string
	notifyErr error
	ttyErr    error
}

func (f *fakeActions) LockSession(_ context.Context, id string) error {
	f.calls = append(f.calls, "lock "+id)
	return nil
}

func (f *fakeActions) TerminateSession(_ context.Context, id string) error {
	f.calls = append(f.calls, "terminate "+id)
	return nil
}

func (f *fakeActions) NotifyDesktop(_ context.Context, uid uint32, notice Notice) error {
	f.calls = append(f.calls, fmt.Sprintf("notify %d critical=%v ask=%v: %s", uid, notice.Critical, notice.AskForTime, notice.Body))
	return f.notifyErr
}

func (f *fakeActions) WriteTTY(tty, message string) error {
	f.calls = append(f.calls, fmt.Sprintf("tty %s: %s", tty, strings.TrimSpace(message)))
	return f.ttyErr
}

type fakeStateSource struct {
	state State
	// notified are the requests the enforcer said it told the user about, as "uid id".
	notified []string
	// events are the events the enforcer recorded and the test has not yet checked.
	events []Event
}

func (f *fakeStateSource) State() State { return f.state }

func (f *fakeStateSource) Enforcing() bool { return f.state.Enforcing() }

func (f *fakeStateSource) RecordEvent(uid uint32, kind EventKind, simulated bool, text string) {
	f.events = append(f.events, Event{UID: uid, Kind: kind, Simulated: simulated, Text: text})
}

func (f *fakeStateSource) MarkRequestNotified(uid uint32, id string) {
	f.notified = append(f.notified, fmt.Sprintf("%d %s", uid, id))
}

type enforcerTest struct {
	t        *testing.T
	source   *fakeSource
	clock    *fakeClock
	state    *fakeStateSource
	actions  *fakeActions
	commands []PendingCommand
	enforcer *Enforcer
}

var (
	plasma = Session{ID: "1", UID: 1000, Class: "user", Seat: "seat0", Type: "wayland", TTY: "tty2", Active: true}
	sshPty = Session{ID: "2", UID: 1000, Class: "user", Type: "tty", TTY: "/dev/pts/3", Remote: true}
)

// managed is a user with a budget of 120 minutes every day, of which minutesLeft are left, the
// default warnings and a grace period of 10 minutes, after which desktop sessions are logged out.
func managed(minutesLeft int) *UserState {
	return &UserState{
		Rules:       UserRules{TimeZone: "UTC"},
		UsedSeconds: map[string]int64{},
		Answer: &Answer{
			Rules: rules.RuleSet{
				BudgetMinutes: []int{120, 120, 120, 120, 120, 120, 120},
				Allowed:       make([][]rules.Window, 7),
				Denied:        make([][]rules.Window, 7),
			},
			WarningMinutes:   []int{10, 2},
			GraceMinutes:     10,
			LogoutAfterGrace: true,
			BudgetDay:        day,
			MinutesLeft:      minutesLeft,
			ServerTime:       noon,
		},
	}
}

// newEnforcerTest starts at noon on a Tuesday with user 1000 managed and 100 minutes left. It
// fails the test on any warning or error logged, except the expectLogs.
func newEnforcerTest(t *testing.T, expectLogs ...string) *enforcerTest {
	captureLogs(t, expectLogs...)
	e := &enforcerTest{
		t:       t,
		source:  newFakeSource(t),
		clock:   &fakeClock{wall: noon},
		state:   &fakeStateSource{state: newState()},
		actions: &fakeActions{},
	}
	e.state.state.Mode = ModeArmed
	e.state.state.Users[1000] = managed(100)
	e.enforcer = NewEnforcer(e.source, e.state, e.takeCommands, e.actions, e.clock.clock(), testTick)
	t.Cleanup(func() {
		if len(e.actions.calls) > 0 {
			t.Errorf("unexpected actions: %q", e.actions.calls)
		}
		if len(e.state.events) > 0 {
			t.Errorf("unexpected events: %+v", e.state.events)
		}
		if len(e.state.notified) > 0 {
			t.Errorf("unexpected requests marked as told: %q", e.state.notified)
		}
	})
	return e
}

func (e *enforcerTest) takeCommands() []PendingCommand {
	taken := e.commands
	e.commands = nil
	return taken
}

func (e *enforcerTest) user(uid uint32) *UserState { return e.state.state.Users[uid] }

func (e *enforcerTest) setLeft(minutes int) { e.user(1000).Answer.MinutesLeft = minutes }

// wantEvents checks the events recorded since the last check, in order; the time and the number
// are the state's to give, so they are not compared.
func (e *enforcerTest) wantEvents(want ...Event) {
	e.t.Helper()
	got := e.state.events
	e.state.events = nil
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		e.t.Errorf("events differ (-want +got):\n%s", diff)
	}
}

// tick is one pass of the enforcer.
func (e *enforcerTest) tick() { e.enforcer.enforce(context.Background()) }

// elapse lets time pass tick by tick.
func (e *enforcerTest) elapse(d time.Duration) {
	for ; d > 0; d -= testTick {
		e.clock.advance(min(d, testTick))
		e.tick()
	}
}

// wantCalls checks all actions since the last check, whatever their order.
func (e *enforcerTest) wantCalls(want ...string) {
	e.t.Helper()
	got := slices.Clone(e.actions.calls)
	e.actions.calls = nil
	slices.Sort(got)
	slices.Sort(want)
	if diff := cmp.Diff(want, got); diff != "" {
		e.t.Errorf("actions differ (-want +got):\n%s", diff)
	}
	e.wantEventsExplainedBy(got)
}

// skipCalls forgets the actions so far, which the test has no use for, but still holds the events
// to them.
func (e *enforcerTest) skipCalls() {
	e.t.Helper()
	e.wantEventsExplainedBy(e.actions.calls)
	e.actions.calls = nil
}

// wantEventsExplainedBy takes the real events recorded since the last check and fails for one that
// no action explains: each needs an action of its kind in the same batch. Fewer events than
// actions is fine, as a lock or a log out is recorded once however often it is tried again.
// Simulated events are left for wantEvents, which says exactly what they are.
func (e *enforcerTest) wantEventsExplainedBy(calls []string) {
	e.t.Helper()
	budget := map[EventKind]int{}
	for _, call := range calls {
		for prefix, kind := range map[string]EventKind{"lock ": EventLock, "terminate ": EventLogout, "notify ": EventNotify, "tty ": EventTerminal} {
			if strings.HasPrefix(call, prefix) {
				budget[kind]++
			}
		}
	}
	var simulated []Event
	for _, event := range e.state.events {
		if event.Simulated {
			simulated = append(simulated, event)
			continue
		}
		if budget[event.Kind]--; budget[event.Kind] < 0 {
			e.t.Errorf("event %+v has no action of its kind in %q", event, calls)
		}
	}
	e.state.events = simulated
}

func locked(s Session) Session {
	s.LockedHint = true
	return s
}

const overNotice = "Screen time is over. You will be logged out in 10 minutes."

func TestEnforcerWarnsOnceAtEachThreshold(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma)

	e.setLeft(15)
	e.tick()
	e.wantCalls()
	e.setLeft(10)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: 10 minutes of screen time left")
	e.tick()
	e.setLeft(9)
	e.tick()
	e.wantCalls()
	e.setLeft(2)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: 2 minutes of screen time left")
	e.setLeft(1)
	e.tick()
	e.wantCalls()

	// The next budget day warns again: 115 of Wednesday's 120 minutes used.
	e.clock.advance(24 * time.Hour)
	e.user(1000).UsedSeconds["2026-12-30"] = 115 * 60
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: 5 minutes of screen time left")
}

func TestEnforcerSendsOnlyTheLowestPassedThreshold(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma)

	e.setLeft(1)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: 1 minute of screen time left")
	e.setLeft(9) // time was added and ran short again: the 10 minute warning had been passed
	e.tick()
	e.wantCalls()
}

func TestEnforcerWarnsBeforeAWindowCloses(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma)
	e.user(1000).Answer.Rules.Allowed[time.Tuesday] = []rules.Window{{Start: 9 * 60, End: 17 * 60}}

	e.clock.wall = time.Date(2026, 12, 29, 16, 40, 0, 0, time.UTC)
	e.tick()
	e.wantCalls()
	e.clock.wall = time.Date(2026, 12, 29, 16, 51, 0, 0, time.UTC)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: Screen time ends at 17:00")
	e.tick()
	e.clock.wall = time.Date(2026, 12, 29, 16, 58, 30, 0, time.UTC)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: Screen time ends at 17:00")
}

func TestEnforcerWarnsAlsoOverSSH(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma, sshPty)

	e.setLeft(10)
	e.tick()
	e.wantCalls(
		"notify 1000 critical=false ask=true: 10 minutes of screen time left",
		"tty /dev/pts/3: screentime: 10 minutes of screen time left",
	)
}

func TestEnforcerLeavesUnmanagedUsersAlone(t *testing.T) {
	e := newEnforcerTest(t)
	e.state.state.Users[1001] = &UserState{UsedSeconds: map[string]int64{}}
	e.source.set(
		Session{ID: "3", UID: 1001, Class: "user", Seat: "seat0", Type: "x11", Active: true},
		Session{ID: "4", UID: 1002, Class: "user", Seat: "seat1", Type: "x11", Active: true},
	)

	e.elapse(11 * time.Minute)
	e.wantCalls()
}

func TestEnforcerIgnoresSessionsThatAreNotUsers(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	greeter := plasma
	greeter.Class = "greeter"
	e.source.set(greeter)

	e.elapse(11 * time.Minute)
	e.wantCalls()
}

func TestEnforcerLocksAndNotifiesWhenOutOfTime(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma, sshPty)

	e.tick()
	e.wantCalls(
		"lock 1",
		"notify 1000 critical=true ask=false: "+overNotice,
		"tty /dev/pts/3: screentime: "+overNotice,
	)
	e.source.set(locked(plasma), sshPty)
	e.tick()
	e.wantCalls()
}

func TestEnforcerOnlyMessagesSessionsWithoutSeat(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(sshPty)

	e.tick()
	e.wantCalls("tty /dev/pts/3: screentime: " + overNotice)
}

func TestEnforcerLocksEveryGraphicalSeatSessionButNotTheTextConsole(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	console := Session{ID: "5", UID: 1000, Class: "user", Seat: "seat0", Type: "tty", TTY: "tty3"}
	background := plasma
	background.ID, background.Active = "6", false
	e.source.set(plasma, console, background)

	e.tick()
	e.wantCalls(
		"lock 1", "lock 6",
		"notify 1000 critical=true ask=false: "+overNotice,
		"tty tty3: screentime: "+overNotice,
	)
}

func TestEnforcerLogsOutWhenStillOutOfTimeAfterTheGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma, sshPty)
	e.tick()
	e.skipCalls()
	e.source.set(locked(plasma), sshPty)

	e.elapse(10*time.Minute - testTick)
	e.wantCalls()
	e.elapse(testTick)
	e.wantCalls("terminate 1", "terminate 2")
}

func TestEnforcerLogsOutAtOnceWithoutGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.user(1000).Answer.GraceMinutes = 0
	e.source.set(plasma)

	e.tick()
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: Screen time is over. You are being logged out.", "terminate 1")
}

func TestEnforcerLocksAgainWhatWasUnlockedDuringTheGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma)
	e.tick()
	e.skipCalls()

	e.source.set(plasma) // unlocked again
	e.elapse(testTick)
	e.wantCalls("lock 1")
}

func TestEnforcerDoesNothingMoreWhenTimeComesBackInTheGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma)
	e.tick()
	e.skipCalls()
	e.source.set(locked(plasma))
	e.elapse(5 * time.Minute)

	e.setLeft(30)
	e.elapse(20 * time.Minute)
	e.wantCalls()

	// The out-of-time mark was cleared: running out again starts a new grace period.
	e.source.set(plasma)
	e.setLeft(0)
	e.tick()
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice)
	e.source.set(locked(plasma))
	e.elapse(9 * time.Minute)
	e.wantCalls()
}

func TestEnforcerDoesNothingMoreWhenAWindowOpensInTheGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.user(1000).Answer.Rules.Denied[time.Tuesday] = []rules.Window{{Start: 17 * 60, End: 17*60 + 5}}
	e.clock.wall = time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)
	e.source.set(plasma)
	e.tick()
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice)
	e.source.set(locked(plasma))

	e.elapse(20 * time.Minute)
	e.wantCalls()
}

func TestEnforcerLocksOnLockNowButOnlyWhatCanBeLocked(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma, sshPty)
	e.commands = []PendingCommand{{UID: 1000, Command: screentimev1.Command_COMMAND_LOCK_NOW}}

	e.tick()
	e.wantCalls("lock 1")
	e.tick() // a command is carried out once
	e.wantCalls()
}

func TestEnforcerLogsOutOnLogOutNow(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0) // out of time as well: the command alone decides, nothing is locked first
	e.source.set(plasma, sshPty)
	e.commands = []PendingCommand{{UID: 1000, Command: screentimev1.Command_COMMAND_LOG_OUT_NOW}}

	e.tick()
	e.wantCalls("terminate 1", "terminate 2")
}

func TestEnforcerIgnoresUnknownCommand(t *testing.T) {
	e := newEnforcerTest(t, "ignoring unknown command")
	e.source.set(plasma)
	e.commands = []PendingCommand{{UID: 1000, Command: screentimev1.Command(99)}}

	e.tick()
	e.wantCalls()
}

func TestEnforcerKeepsUsersIndependent(t *testing.T) {
	e := newEnforcerTest(t)
	e.state.state.Users[1001] = managed(100)
	e.setLeft(0)
	sibling := Session{ID: "3", UID: 1001, Class: "user", Seat: "seat0", Type: "x11", Active: true}
	e.source.set(plasma, sibling)

	e.tick()
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice)
	e.source.set(locked(plasma), sibling)
	e.elapse(10 * time.Minute)
	e.wantCalls("terminate 1")
}

func TestEnforcerGoesOnWhenNotifyingFails(t *testing.T) {
	e := newEnforcerTest(t, "desktop notification failed", "terminal message failed")
	e.actions.notifyErr = errors.New("no bus")
	e.actions.ttyErr = errors.New("no such terminal")
	e.setLeft(0)
	e.source.set(plasma, sshPty)

	e.tick()
	e.wantCalls(
		"lock 1",
		"notify 1000 critical=true ask=false: "+overNotice,
		"tty /dev/pts/3: screentime: "+overNotice,
	)
	e.source.set(locked(plasma), sshPty)
	e.elapse(10 * time.Minute)
	e.wantCalls("terminate 1", "terminate 2")
}

func TestEnforcerKeepsCommandsWhenSessionsCantBeListed(t *testing.T) {
	e := newEnforcerTest(t, "listing sessions to enforce the limits, trying again next tick")
	e.source.set(plasma)
	e.source.err = errors.New("logind gone")
	e.commands = []PendingCommand{{UID: 1000, Command: screentimev1.Command_COMMAND_LOCK_NOW}}

	e.tick()
	e.wantCalls()
	e.source.err = nil
	e.tick()
	e.wantCalls("lock 1")
}

const logoutNotice = "Screen time is over. You are being logged out."

func TestEnforcerLogsOutAtOnceWhoeverLogsInAfterTheGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma)
	e.tick()
	e.elapse(10 * time.Minute)
	e.skipCalls()

	e.source.set() // logged out
	e.elapse(time.Minute)
	e.wantCalls()

	e.source.set(Session{ID: "7", UID: 1000, Class: "user", Seat: "seat0", Type: "wayland", Active: true})
	e.tick()
	e.wantCalls("lock 7", "notify 1000 critical=true ask=false: "+logoutNotice, "terminate 7")
}

func TestEnforcerContinuesTheGracePeriodAcrossLogins(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma)
	e.tick()
	e.skipCalls()
	e.source.set()
	e.elapse(5 * time.Minute)

	again := plasma
	again.ID = "8"
	e.source.set(again)
	e.tick()
	e.wantCalls("lock 8", "notify 1000 critical=true ask=false: Screen time is over. You will be logged out in 5 minutes.")
	e.source.set(locked(again))
	e.elapse(5*time.Minute - testTick)
	e.wantCalls()
	e.elapse(testTick)
	e.wantCalls("terminate 8")
}

func TestEnforcerStartsANewGracePeriodOnANewBudgetDay(t *testing.T) {
	e := newEnforcerTest(t)
	for _, weekday := range []time.Weekday{time.Tuesday, time.Wednesday} {
		e.user(1000).Answer.Rules.Denied[weekday] = []rules.Window{{Start: 0, End: 24 * 60}}
	}
	e.source.set(locked(plasma))
	e.tick()
	e.wantCalls("notify 1000 critical=true ask=false: " + overNotice)
	e.elapse(9 * time.Minute)
	e.wantCalls()

	e.clock.advance(12 * time.Hour) // past midnight, still denied
	e.tick()
	e.wantCalls("notify 1000 critical=true ask=false: " + overNotice)
}

func TestEnforcerNoticesASessionStartedDuringTheGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(locked(plasma))
	e.tick()
	e.wantCalls("notify 1000 critical=true ask=false: " + overNotice)
	e.elapse(3 * time.Minute)

	e.source.set(locked(plasma), sshPty)
	e.tick()
	e.wantCalls("tty /dev/pts/3: screentime: Screen time is over. You will be logged out in 7 minutes.")
	e.tick()
	e.wantCalls()
}

func TestEnforcerIgnoresCommandsForUnmanagedUsers(t *testing.T) {
	e := newEnforcerTest(t)
	e.state.state.Users[1001] = &UserState{UsedSeconds: map[string]int64{}}
	other := Session{ID: "3", UID: 1001, Class: "user", Seat: "seat0", Type: "x11", Active: true}
	nobody := Session{ID: "4", UID: 1002, Class: "user", Seat: "seat1", Type: "x11", Active: true}
	e.source.set(other, nobody)
	e.commands = []PendingCommand{
		{UID: 1001, Command: screentimev1.Command_COMMAND_LOCK_NOW},
		{UID: 1001, Command: screentimev1.Command_COMMAND_LOG_OUT_NOW},
		{UID: 1002, Command: screentimev1.Command_COMMAND_LOG_OUT_NOW},
	}

	e.tick()
	e.wantCalls()
}

func TestEnforcerLogOutCommandWithoutSessionsDoesNothing(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set()
	e.commands = []PendingCommand{{UID: 1000, Command: screentimev1.Command_COMMAND_LOG_OUT_NOW}}

	e.tick()
	e.wantCalls()
}

const stayNotice = "Screen time is over. The screen stays locked."

// keepLocked is the default of a child: desktop sessions are locked, never ended.
func (e *enforcerTest) keepLocked() { e.user(1000).Answer.LogoutAfterGrace = false }

func TestEnforcerOnlyLocksDesktopSessionsWhenLogoutIsOff(t *testing.T) {
	e := newEnforcerTest(t)
	e.keepLocked()
	e.setLeft(0)
	e.source.set(plasma)

	e.tick()
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+stayNotice)
	e.source.set(plasma) // unlocked again, locked again
	e.tick()
	e.wantCalls("lock 1")
	e.source.set(locked(plasma))
	e.elapse(time.Hour)
	e.wantCalls()

	e.source.set(plasma)
	e.tick()
	e.wantCalls("lock 1")
}

func TestEnforcerLocksANewDesktopLoginWhenLogoutIsOffAfterTheGracePeriod(t *testing.T) {
	e := newEnforcerTest(t)
	e.keepLocked()
	e.setLeft(0)
	e.source.set(locked(plasma))
	e.tick()
	e.wantCalls("notify 1000 critical=true ask=false: " + stayNotice)
	e.elapse(10 * time.Minute)
	e.source.set()
	e.elapse(time.Minute)

	login := Session{ID: "7", UID: 1000, Class: "user", Seat: "seat0", Type: "wayland", Active: true}
	e.source.set(login)
	e.tick()
	e.wantCalls("lock 7", "notify 1000 critical=true ask=false: "+stayNotice)
	e.source.set(locked(login))
	e.elapse(time.Minute)
	e.wantCalls()
}

func TestEnforcerEndsSessionsThatCantBeLockedAfterTheGracePeriodWhenLogoutIsOff(t *testing.T) {
	e := newEnforcerTest(t)
	e.keepLocked()
	e.setLeft(0)
	console := Session{ID: "5", UID: 1000, Class: "user", Seat: "seat0", Type: "tty", TTY: "tty3"}
	e.source.set(plasma, sshPty, console)

	e.tick()
	e.wantCalls(
		"lock 1",
		"notify 1000 critical=true ask=false: "+stayNotice,
		"tty /dev/pts/3: screentime: "+overNotice,
		"tty tty3: screentime: "+overNotice,
	)
	e.source.set(locked(plasma), sshPty, console)
	e.elapse(10*time.Minute - testTick)
	e.wantCalls()
	e.elapse(testTick)
	e.wantCalls("terminate 2", "terminate 5")
}

func TestEnforcerEndsAConsoleSessionAfterTheGracePeriodWhenLogoutIsOn(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	console := Session{ID: "5", UID: 1000, Class: "user", Seat: "seat0", Type: "tty", TTY: "tty3"}
	e.source.set(console)

	e.tick()
	e.wantCalls("tty tty3: screentime: " + overNotice)
	e.elapse(10 * time.Minute)
	e.wantCalls("terminate 5")
}

func TestEnforcerLogOutNowEndsEverythingWhenLogoutIsOff(t *testing.T) {
	e := newEnforcerTest(t)
	e.keepLocked()
	e.source.set(plasma, sshPty)
	e.commands = []PendingCommand{{UID: 1000, Command: screentimev1.Command_COMMAND_LOG_OUT_NOW}}

	e.tick()
	e.wantCalls("terminate 1", "terminate 2")
}

// logLevels records the level of every "locking session" line, from debug up, until the test ends.
func logLevels(t *testing.T) *[]string {
	t.Helper()
	var levels []string
	previous := log.Logger
	log.Logger = zerolog.New(io.Discard).Level(zerolog.DebugLevel).Hook(zerolog.HookFunc(
		func(_ *zerolog.Event, level zerolog.Level, message string) {
			if message == "locking session" {
				levels = append(levels, level.String())
			}
		}))
	t.Cleanup(func() { log.Logger = previous })
	return &levels
}

func TestEnforcerLogsTheFirstLockOfAnOutOfTimePeriodAtInfoAndRepeatsAtDebug(t *testing.T) {
	e := newEnforcerTest(t)
	levels := logLevels(t)
	e.setLeft(0)
	e.source.set(plasma) // stays unlocked, as with a desktop that sets no LockedHint
	e.elapse(3 * testTick)
	e.skipCalls()
	if diff := cmp.Diff([]string{"info", "debug", "debug"}, *levels); diff != "" {
		t.Errorf("log levels of the locks differ (-want +got):\n%s", diff)
	}

	// Time comes back and runs out again: a new period.
	e.setLeft(30)
	e.tick()
	e.setLeft(0)
	*levels = nil
	e.tick()
	e.skipCalls()
	if diff := cmp.Diff([]string{"info"}, *levels); diff != "" {
		t.Errorf("log levels of the lock in the new period differ (-want +got):\n%s", diff)
	}
}
