package client

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// grantUntil is a grant that ends at the given time of day on the test day.
func grantUntil(hour, minute int, counts bool) rules.Grant {
	return rules.Grant{Until: time.Date(2026, 12, 29, hour, minute, 0, 0, time.UTC), Counts: counts}
}

func TestPollStoresTheGrantAndAnAnswerWithoutOneClearsIt(t *testing.T) {
	p := newPollerTest(t, newState())
	p.setSessions(unlocked(1000))
	granted := loginState(day, 100)
	granted.GrantUntil = timestamppb.New(grantUntil(13, 0, true).Until)
	granted.GrantCounts = true
	p.script(answerOf(1000, granted), answerOf(1000, loginState(day, 100)))

	p.mustPoll(t)
	if diff := cmp.Diff(grantUntil(13, 0, true), p.answer(1000).Grant); diff != "" {
		t.Errorf("grant after the first answer (-want +got):\n%s", diff)
	}
	p.mustPoll(t)
	if diff := cmp.Diff(rules.Grant{}, p.answer(1000).Grant); diff != "" {
		t.Errorf("grant after the second answer (-want +got):\n%s", diff)
	}
}

func TestAnswerWithAGrantSurvivesTheStateFile(t *testing.T) {
	captureLogs(t)
	path := filepath.Join(t.TempDir(), "state.json")
	want := newState()
	want.Mode = ModeArmed
	want.Users[1000] = managed(100)
	want.Users[1000].Answer.Grant = grantUntil(13, 0, true)

	if err := SaveState(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("state differs (-want +got):\n%s", diff)
	}
}

func TestStatusGrantLiftsAWindowOfflineUntilItEnds(t *testing.T) {
	captureLogs(t)
	state := statusState(map[string]int64{day: 630})
	answer := state.Users[1000].Answer
	answer.Rules.Denied[2] = []rules.Window{{Start: 12*60 + 30, End: 14 * 60}}
	answer.Grant = grantUntil(13, 0, true)

	during, err := state.Status(1000, noon.Add(40*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !during.Allowed || !during.GrantActive || !during.GrantCounts || !during.NextChange.Equal(grantUntil(13, 0, true).Until) {
		t.Errorf("at 12:40 status %+v, want allowed by the grant until 13:00", during)
	}
	after, err := state.Status(1000, noon.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if after.Allowed || after.GrantActive || after.Reason != rules.ReasonDeniedWindow {
		t.Errorf("at 13:00 status %+v, want denied by the window again", after)
	}
}

func TestStatusOfAnEmptyBudgetDependsOnTheGrantKind(t *testing.T) {
	captureLogs(t)
	for name, tc := range map[string]struct {
		counts      bool
		wantAllowed bool
	}{
		"counting grant, budget still ends use": {counts: true, wantAllowed: false},
		"non-counting grant lifts the budget":   {counts: false, wantAllowed: true},
	} {
		t.Run(name, func(t *testing.T) {
			state := statusState(map[string]int64{day: 600 + 100*60})
			state.Users[1000].Answer.Grant = grantUntil(13, 0, tc.counts)

			got, err := state.Status(1000, noon)
			if err != nil {
				t.Fatal(err)
			}
			if got.Allowed != tc.wantAllowed || got.MinutesLeft != 0 || !got.GrantActive {
				t.Errorf("status %+v, want allowed %v with 0 minutes left under the grant", got, tc.wantAllowed)
			}
		})
	}
}

func TestCounterDoesNotCountDuringANonCountingGrant(t *testing.T) {
	state := newState()
	state.Users[1000] = managed(100)
	state.Users[1000].Answer.Grant = grantUntil(12, 1, false)
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))

	c.elapse(55 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{})
	// The tick that ends exactly when the grant does belongs to the moment after it and counts.
	c.elapse(5 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{day: 5})
	c.elapse(60 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{day: 65})
}

func TestCounterCountsDuringACountingGrant(t *testing.T) {
	state := newState()
	state.Users[1000] = managed(100)
	state.Users[1000].Answer.Grant = grantUntil(12, 1, true)
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))

	c.elapse(30 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{day: 30})
}

func TestCounterGrantOfOneUserDoesNotStopAnother(t *testing.T) {
	state := newState()
	state.Users[1000] = managed(100)
	state.Users[1000].Answer.Grant = grantUntil(13, 0, false)
	state.Users[1001] = managed(100)
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000), unlocked(1001))

	c.elapse(10 * time.Second)
	c.wantUsed(t, 1000, map[string]int64{})
	c.wantUsed(t, 1001, map[string]int64{day: 10})
}

func TestEnforcerDoesNotLockDuringAGrantOutsideAWindow(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma)
	e.user(1000).Answer.Rules.Allowed[time.Tuesday] = []rules.Window{{Start: 9 * 60, End: 11 * 60}}
	e.user(1000).Answer.Grant = grantUntil(12, 30, false)

	e.tick()
	e.wantCalls()
}

func TestEnforcerWarnsBeforeAGrantEnds(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma)
	e.user(1000).Answer.Rules.Allowed[time.Tuesday] = []rules.Window{{Start: 9 * 60, End: 11 * 60}}
	e.user(1000).Answer.Grant = grantUntil(12, 30, false)

	e.clock.wall = time.Date(2026, 12, 29, 12, 19, 0, 0, time.UTC)
	e.tick()
	e.wantCalls()
	e.clock.wall = time.Date(2026, 12, 29, 12, 21, 0, 0, time.UTC)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: Screen time ends at 12:30")
	e.clock.wall = time.Date(2026, 12, 29, 12, 29, 0, 0, time.UTC)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: Screen time ends at 12:30")
}

func TestEnforcerWarnsOfTheGrantEndPastAChangeThatLeavesUseAllowed(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma)
	// The window closes at 12:25, under the grant, which ends at 12:30.
	e.user(1000).Answer.Rules.Allowed[time.Tuesday] = []rules.Window{{Start: 9 * 60, End: 12*60 + 25}}
	e.user(1000).Answer.Grant = grantUntil(12, 30, true)

	e.clock.wall = time.Date(2026, 12, 29, 12, 21, 0, 0, time.UTC)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: Screen time ends at 12:30")
}

func TestEnforcerLocksWhenTheGrantEnds(t *testing.T) {
	e := newEnforcerTest(t)
	e.source.set(plasma)
	e.user(1000).Answer.Rules.Allowed[time.Tuesday] = []rules.Window{{Start: 9 * 60, End: 11 * 60}}
	e.user(1000).Answer.Grant = grantUntil(12, 30, false)

	e.clock.wall = time.Date(2026, 12, 29, 12, 29, 55, 0, time.UTC)
	e.tick()
	e.wantCalls("notify 1000 critical=false ask=true: Screen time ends at 12:30")
	e.clock.advance(5 * time.Second)
	e.tick()
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice)
}

func TestEnforcerLocksDuringACountingGrantWithAnEmptyBudget(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma)
	e.user(1000).Answer.Rules.Allowed[time.Tuesday] = []rules.Window{{Start: 9 * 60, End: 11 * 60}}
	e.user(1000).Answer.Grant = grantUntil(13, 0, true)

	e.tick()
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice)
}
