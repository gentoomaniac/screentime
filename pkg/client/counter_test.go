package client

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

const testTick = 5 * time.Second

// fakeSource fails the test when asked for sessions before the test said what they are.
type fakeSource struct {
	t        *testing.T
	sessions []Session
	scripted bool
	err      error
	changes  chan struct{}
}

func newFakeSource(t *testing.T) *fakeSource {
	return &fakeSource{t: t, changes: make(chan struct{}, 1)}
}

func (f *fakeSource) set(sessions ...Session) {
	f.sessions, f.scripted = sessions, true
}

func (f *fakeSource) Sessions(context.Context) ([]Session, error) {
	if !f.scripted {
		f.t.Error("unscripted Sessions call")
	}
	return f.sessions, f.err
}

func (f *fakeSource) Changed() <-chan struct{} { return f.changes }

// fakeClock moves wall and monotonic time separately, as a changed system clock does.
type fakeClock struct {
	wall time.Time
	mono time.Duration
}

func (f *fakeClock) clock() Clock {
	return Clock{Wall: func() time.Time { return f.wall }, Mono: func() time.Duration { return f.mono }}
}

// advance is time passing for real.
func (f *fakeClock) advance(d time.Duration) {
	f.wall = f.wall.Add(d)
	f.mono += d
}

type counterTest struct {
	source  *fakeSource
	clock   *fakeClock
	counter *Counter
}

// newCounterTest fails the test on any warning or error logged, except the expectLogs.
func newCounterTest(t *testing.T, wall time.Time, state State, expectLogs ...string) *counterTest {
	captureLogs(t, expectLogs...)
	source := newFakeSource(t)
	clock := &fakeClock{wall: wall}
	return &counterTest{source: source, clock: clock, counter: NewCounter(source, clock.clock(), state, testTick)}
}

// setSessions replaces the sessions the way a logind change does.
func (c *counterTest) setSessions(sessions ...Session) {
	c.source.set(sessions...)
	c.counter.refresh(context.Background())
}

// elapse lets time pass in ticks, as Run would count it.
func (c *counterTest) elapse(d time.Duration) {
	for ; d > 0; d -= testTick {
		c.clock.advance(min(d, testTick))
		c.counter.accrue()
	}
}

func (c *counterTest) used(uid uint32) map[string]int64 {
	user := c.counter.State().Users[uid]
	if user == nil {
		return nil
	}
	return user.UsedSeconds
}

func (c *counterTest) wantUsed(t *testing.T, uid uint32, want map[string]int64) {
	t.Helper()
	if diff := cmp.Diff(want, c.used(uid)); diff != "" {
		t.Errorf("uid %d used seconds differ (-want +got):\n%s", uid, diff)
	}
}

var (
	noon = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	day  = "2026-12-29"
	// noonHour is the hour of noon in the local time zone, which counts until the rules name another.
	noonHour = noon.In(time.Local).Hour()
)

func unlocked(uid uint32) Session {
	return Session{ID: "s", UID: uid, Class: "user", Seat: "seat0", Active: true}
}

func TestCounterLockAndUnlock(t *testing.T) {
	c := newCounterTest(t, noon, newState())
	c.setSessions(unlocked(1000))
	c.elapse(10 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{day: 10})

	locked := unlocked(1000)
	locked.LockedHint = true
	c.setSessions(locked)
	c.elapse(10 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{day: 10})

	c.setSessions(unlocked(1000))
	c.elapse(5 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{day: 15})
}

func TestCounterKeepsCountingWhenLogindFails(t *testing.T) {
	c := newCounterTest(t, noon, newState(), "listing sessions, keeping the last list")
	c.setSessions(unlocked(1000))
	c.elapse(5 * time.Second)

	c.source.err = errors.New("logind gone")
	c.counter.refresh(context.Background())
	c.elapse(5 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{day: 10})
}

func TestCounterChangeCountsTimeUpToTheChange(t *testing.T) {
	c := newCounterTest(t, noon, newState())
	c.setSessions(unlocked(1000))

	c.clock.advance(3 * time.Second) // no tick yet, then the session locks
	locked := unlocked(1000)
	locked.LockedHint = true
	c.setSessions(locked)
	c.elapse(10 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{day: 3})
}

func TestCounterWhichSessionsCount(t *testing.T) {
	inactive := unlocked(1001)
	inactive.Active = false
	ssh := Session{ID: "ssh", UID: 1002, Class: "user", Type: "tty", Remote: true, LockedHint: true}
	greeter := Session{ID: "g", UID: 1003, Class: "greeter", Seat: "seat0", Active: true}
	second := unlocked(1000)
	second.ID = "second"
	lockedSecond := unlocked(1004)
	lockedSecond.LockedHint = true

	c := newCounterTest(t, noon, newState())
	c.setSessions(unlocked(1000), second, inactive, ssh, greeter, lockedSecond)
	c.elapse(10 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{day: 10}) // two sessions, counted once
	c.wantUsed(t, 1001, nil)                       // unlocked but not in front
	c.wantUsed(t, 1002, map[string]int64{day: 10}) // SSH counts while it exists
	c.wantUsed(t, 1003, nil)                       // not a user session
	c.wantUsed(t, 1004, nil)                       // locked
}

func TestCounterTwoUsersAtOnce(t *testing.T) {
	c := newCounterTest(t, noon, newState())
	c.setSessions(unlocked(1000), Session{ID: "ssh", UID: 1001, Class: "user"})
	c.elapse(5 * time.Second)

	locked := unlocked(1000)
	locked.LockedHint = true
	c.setSessions(locked, Session{ID: "ssh", UID: 1001, Class: "user"})
	c.elapse(10 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{day: 5})
	c.wantUsed(t, 1001, map[string]int64{day: 15})
}

func TestCounterBudgetDayChange(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules UserRules
		start time.Time
		want  map[string]int64
	}{
		{
			name:  "midnight",
			rules: UserRules{TimeZone: "UTC"},
			start: time.Date(2026, 12, 29, 23, 59, 40, 0, time.UTC),
			// The tick ending exactly at 00:00:00 already belongs to the new day.
			want: map[string]int64{"2026-12-29": 15, "2026-12-30": 15},
		},
		{
			name:  "reset at 04:00",
			rules: UserRules{TimeZone: "UTC", ResetMinute: 240},
			start: time.Date(2026, 12, 30, 3, 59, 40, 0, time.UTC),
			want:  map[string]int64{"2026-12-29": 15, "2026-12-30": 15},
		},
		{
			name:  "reset in another time zone",
			rules: UserRules{TimeZone: "Asia/Tokyo"},
			start: time.Date(2026, 12, 29, 14, 59, 40, 0, time.UTC), // 23:59:40 in Tokyo
			want:  map[string]int64{"2026-12-29": 15, "2026-12-30": 15},
		},
		{
			name:  "local time zone before rules are known",
			start: time.Date(2026, 12, 29, 23, 59, 40, 0, time.Local),
			want:  map[string]int64{"2026-12-29": 15, "2026-12-30": 15},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newState()
			state.Users[1000] = &UserState{Rules: tc.rules, UsedSeconds: map[string]int64{}}
			c := newCounterTest(t, tc.start, state)
			c.setSessions(unlocked(1000))
			c.elapse(30 * time.Second)

			c.wantUsed(t, 1000, tc.want)
		})
	}
}

func TestCounterKeepsTwoBudgetDays(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{UsedSeconds: map[string]int64{"2026-12-27": 100, "2026-12-28": 200}}
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))
	c.elapse(5 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{"2026-12-28": 200, day: 5})
}

func TestCounterBackwardClockJumpKeepsOtherDays(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{
		Rules:       UserRules{TimeZone: "UTC"},
		UsedSeconds: map[string]int64{day: 50, "2026-12-30": 7},
	}
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))

	c.clock.wall = c.clock.wall.Add(-72 * time.Hour)
	c.elapse(5 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{"2026-12-26": 5, day: 50, "2026-12-30": 7})
}

func TestCounterInvalidRulesCountWithDefaults(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{Rules: UserRules{ResetMinute: 99999, TimeZone: "UTC"}}
	// One warning per tick.
	c := newCounterTest(t, time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local), state,
		"invalid rules, counting with the defaults", "invalid rules, counting with the defaults")
	c.setSessions(unlocked(1000))
	c.elapse(10 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{day: 10})
}

func TestCounterDropsPartOfSecondWhenUseStops(t *testing.T) {
	c := newCounterTest(t, noon, newState())
	c.setSessions(unlocked(1000))
	c.clock.advance(500 * time.Millisecond)

	locked := unlocked(1000)
	locked.LockedHint = true
	c.setSessions(locked) // counts the half second, then locked
	c.elapse(5 * time.Second)
	c.setSessions(unlocked(1000))
	c.clock.advance(500 * time.Millisecond)
	c.counter.accrue()

	c.wantUsed(t, 1000, map[string]int64{day: 0})
}

func TestCounterIgnoresWallClockJumps(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{Rules: UserRules{TimeZone: "UTC"}}
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))
	c.elapse(5 * time.Second)

	c.clock.wall = c.clock.wall.Add(5 * time.Hour) // clock set forward
	c.elapse(5 * time.Second)
	c.clock.wall = c.clock.wall.Add(-48 * time.Hour) // and far back
	c.elapse(5 * time.Second)

	var total int64
	for _, seconds := range c.used(1000) {
		total += seconds
	}
	if total != 15 {
		t.Errorf("counted %d seconds in total, want 15 (%v)", total, c.used(1000))
	}
}

func TestCounterSuspendGapCountsOneTick(t *testing.T) {
	c := newCounterTest(t, noon, newState())
	c.setSessions(unlocked(1000))
	c.elapse(5 * time.Second)

	c.clock.advance(3 * time.Hour) // stalled, no tick in between
	c.counter.accrue()
	c.elapse(5 * time.Second)

	c.wantUsed(t, 1000, map[string]int64{day: 15})
}

func TestCounterCarriesPartsOfSeconds(t *testing.T) {
	c := newCounterTest(t, noon, newState())
	c.setSessions(unlocked(1000))
	for range 4 {
		c.clock.advance(1500 * time.Millisecond)
		c.counter.accrue()
	}

	c.wantUsed(t, 1000, map[string]int64{day: 6})
}

func TestCounterContinuesFromSavedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	first := newCounterTest(t, noon, newState())
	first.setSessions(unlocked(1000))
	first.elapse(10 * time.Second)
	if err := SaveState(path, first.counter.State()); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadState(path, noon)
	if err != nil {
		t.Fatal(err)
	}
	second := newCounterTest(t, noon.Add(time.Hour), loaded)
	second.setSessions(unlocked(1000))
	second.elapse(5 * time.Second)

	second.wantUsed(t, 1000, map[string]int64{day: 15})
}

func TestCounterRunCountsAndSavesOnExit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	captureLogs(t)
	source := newFakeSource(t)
	source.set(unlocked(1000))
	// Every reading of the monotonic time is a second later than the one before.
	var mono time.Duration
	clock := Clock{
		Wall: func() time.Time { return noon },
		Mono: func() time.Duration { mono += time.Second; return mono },
	}
	counter := NewCounter(source, clock, newState(), time.Hour)

	ctx, cancel := context.WithCancel(t.Context())
	cancel() // Run reads the sessions, then sees the end and must count the last second and save
	if err := counter.Run(ctx, path); err != nil {
		t.Fatal(err)
	}

	saved, err := LoadState(path, noon)
	if err != nil {
		t.Fatal(err)
	}
	var hours [24]int64
	hours[noonHour] = 1
	want := map[uint32]*UserState{1000: {UsedSeconds: map[string]int64{day: 1}, HourSeconds: map[string][24]int64{day: hours}}}
	if diff := cmp.Diff(want, saved.Users); diff != "" {
		t.Errorf("saved users differ (-want +got):\n%s", diff)
	}
}

func (c *counterTest) wantOvertime(t *testing.T, uid uint32, want map[string]int64) {
	t.Helper()
	var got map[string]int64
	if user := c.counter.State().Users[uid]; user != nil {
		got = user.OvertimeSeconds
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("uid %d overtime seconds differ (-want +got):\n%s", uid, diff)
	}
}

func TestCounterCountsUseWhileNotAllowedAsOvertime(t *testing.T) {
	state := newState()
	state.Users[1000] = managed(1)
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000), Session{ID: "ssh", UID: 1001, Class: "user"})

	c.elapse(90 * time.Second)

	// The first minute used up the budget, the other 30 seconds came after it.
	c.wantUsed(t, 1000, map[string]int64{day: 90})
	c.wantOvertime(t, 1000, map[string]int64{day: 30})
	// Nothing is limited for a user the server doesn't manage.
	c.wantOvertime(t, 1001, nil)
}

// overtimeOf counts 30 seconds of use by user 1000 from noon, which all of its tests expect to be counted as used.
func overtimeOf(t *testing.T, user *UserState, expectLogs ...string) *counterTest {
	t.Helper()
	state := newState()
	state.Users[1000] = user
	c := newCounterTest(t, noon, state, expectLogs...)
	c.setSessions(unlocked(1000))
	c.elapse(30 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{day: 30})
	return c
}

func TestCounterCountsOvertimeInAClosedWindowWithBudgetLeft(t *testing.T) {
	user := managed(100)
	user.Answer.Rules.Denied[time.Tuesday] = []rules.Window{{Start: 11 * 60, End: 13 * 60}}

	overtimeOf(t, user).wantOvertime(t, 1000, map[string]int64{day: 30})
}

func TestCounterCountsNoOvertimeInAnOpenWindow(t *testing.T) {
	user := managed(100)
	user.Answer.Rules.Allowed[time.Tuesday] = []rules.Window{{Start: 11 * 60, End: 13 * 60}}

	overtimeOf(t, user).wantOvertime(t, 1000, nil)
}

func TestCounterCountsNoOvertimeUnderACountingGrant(t *testing.T) {
	// A counting grant lifts a closed window, though not an empty budget.
	user := managed(100)
	user.Answer.Rules.Denied[time.Tuesday] = []rules.Window{{Start: 11 * 60, End: 13 * 60}}
	user.Answer.Grant = rules.Grant{Until: noon.Add(time.Hour), Counts: true}

	overtimeOf(t, user).wantOvertime(t, 1000, nil)
}

func TestCounterCountsNoOvertimeWhenTheStatusCantBeWorkedOut(t *testing.T) {
	user := managed(0)
	user.Answer.Rules.ResetMinute = 99999

	overtimeOf(t, user).wantOvertime(t, 1000, nil)
}

func TestCounterKeepsOvertimeOfTwoBudgetDays(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{
		UsedSeconds:     map[string]int64{"2026-12-27": 100, "2026-12-28": 200},
		OvertimeSeconds: map[string]int64{"2026-12-27": 10, "2026-12-28": 20},
	}
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))
	c.elapse(5 * time.Second)

	c.wantOvertime(t, 1000, map[string]int64{"2026-12-28": 20})
}

func TestCounterCountsHoursInTheRulesTimeZone(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{Rules: UserRules{TimeZone: "Asia/Tokyo"}}
	// 23:59:40 UTC is 08:59:40 in Tokyo; the tick ending at 09:00:00 belongs to hour 9.
	c := newCounterTest(t, time.Date(2026, 12, 29, 23, 59, 40, 0, time.UTC), state)
	c.setSessions(unlocked(1000))

	c.elapse(30 * time.Second)

	got := c.counter.State().Users[1000].HourSeconds
	want := map[string][24]int64{"2026-12-30": {8: 15, 9: 15}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("hour seconds differ (-want +got):\n%s", diff)
	}
}

func TestCounterPrunesHoursWithTheBudgetDays(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{
		Rules: UserRules{TimeZone: "UTC"},
		HourSeconds: map[string][24]int64{
			"2026-12-27": {1: 60},
			"2026-12-28": {2: 60},
			day:          {3: 60},
		},
	}
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))

	c.elapse(testTick)

	got := c.counter.State().Users[1000].HourSeconds
	want := map[string][24]int64{"2026-12-28": {2: 60}, day: {3: 60, 12: 5}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("hour seconds differ (-want +got):\n%s", diff)
	}
}

func TestCounterCapsAnHourThatRepeatsWhenTheClocksGoBack(t *testing.T) {
	state := newState()
	state.Users[1000] = &UserState{Rules: UserRules{TimeZone: "Europe/Berlin"}}
	// Berlin goes from 03:00 CEST back to 02:00 CET at 01:00 UTC, so hour 2 lasts from 00:00 to
	// 02:00 UTC. The day has 25 hours.
	c := newCounterTest(t, time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC), state)
	c.setSessions(unlocked(1000))

	c.elapse(2 * time.Hour)

	user := c.counter.State().Users[1000]
	want := map[string][24]int64{"2026-10-25": {2: 3600, 3: testTick.Milliseconds() / 1000}}
	if diff := cmp.Diff(want, user.HourSeconds); diff != "" {
		t.Errorf("hour seconds differ (-want +got):\n%s", diff)
	}
	if got := user.UsedSeconds["2026-10-25"]; got != 7200 {
		t.Errorf("used seconds = %d, want the whole 7200", got)
	}
}
