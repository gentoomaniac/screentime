package client

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// statusState has one managed user, 1000, whose answer came on Tuesday 2026-12-29 at noon UTC:
// 100 minutes left of a Tuesday budget of 120, with 10.5 minutes (630 s) used by then. Wednesday's
// budget is 60 minutes.
func statusState(used map[string]int64) State {
	state := newState()
	state.Mode = ModeArmed
	state.Users[1000] = &UserState{
		Rules:       UserRules{TimeZone: "UTC"},
		UsedSeconds: used,
		Answer: &Answer{
			Rules: rules.RuleSet{
				BudgetMinutes: []int{90, 90, 120, 60, 90, 90, 90},
				Allowed:       make([][]rules.Window, 7),
				Denied:        make([][]rules.Window, 7),
			},
			BudgetDay:           day,
			MinutesLeft:         100,
			ServerTime:          noon,
			UsedSecondsAtAnswer: 630,
		},
	}
	return state
}

func TestStatusCountsDownOnTheSameDay(t *testing.T) {
	captureLogs(t)
	for name, tc := range map[string]struct {
		used     int64
		wantLeft int
	}{
		"nothing since the answer":    {used: 630, wantLeft: 100},
		"less than a whole minute":    {used: 659, wantLeft: 100},
		"five minutes":                {used: 900, wantLeft: 95},
		"whole minutes of the totals": {used: 661, wantLeft: 99}, // 600 s is exactly 10 minutes, 661 s is 11
		"never above the answer":      {used: 300, wantLeft: 100},
		"more than is left":           {used: 600 + 101*60, wantLeft: 0},
		"exactly what is left":        {used: 600 + 100*60, wantLeft: 0},
		"one minute left":             {used: 600 + 99*60, wantLeft: 1},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := statusState(map[string]int64{day: tc.used}).Status(1000, noon)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Managed || got.MinutesLeft != tc.wantLeft || got.Allowed != (tc.wantLeft > 0) {
				t.Errorf("status %+v, want managed with %d minutes left, allowed %v", got, tc.wantLeft, tc.wantLeft > 0)
			}
			if tc.wantLeft == 0 && got.Reason != rules.ReasonBudgetUsedUp {
				t.Errorf("reason %q, want %q", got.Reason, rules.ReasonBudgetUsedUp)
			}
		})
	}
}

func TestStatusKeepsExtraMinutesOfTheAnswer(t *testing.T) {
	captureLogs(t)
	state := statusState(map[string]int64{day: 600 + 10*60})
	state.Users[1000].Answer.MinutesLeft = 150 // 120 budget plus 30 extra, 10 used

	got, err := state.Status(1000, noon)
	if err != nil {
		t.Fatal(err)
	}
	if got.MinutesLeft != 140 {
		t.Errorf("minutes left %d, want 140", got.MinutesLeft)
	}
}

func TestStatusAfterRolloverUsesTheNewWeekdaysFullBudget(t *testing.T) {
	captureLogs(t)
	wednesday := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	state := statusState(map[string]int64{day: 3000, "2026-12-30": 600})

	got, err := state.Status(1000, wednesday)
	if err != nil {
		t.Fatal(err)
	}
	// Wednesday's 60 minutes less the 10 used since midnight; the answer's 100 left don't carry.
	if !got.Allowed || got.MinutesLeft != 50 || got.BudgetDay != "2026-12-30" {
		t.Errorf("status %+v, want allowed with 50 minutes left on 2026-12-30", got)
	}
}

func TestStatusAfterRolloverWithoutUse(t *testing.T) {
	captureLogs(t)
	got, err := statusState(map[string]int64{day: 3000}).Status(1000, time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if got.MinutesLeft != 60 {
		t.Errorf("minutes left %d, want Wednesday's 60", got.MinutesLeft)
	}
}

func TestStatusWindowClosesOffline(t *testing.T) {
	captureLogs(t)
	state := statusState(map[string]int64{day: 600})
	state.Users[1000].Answer.Rules.Denied[2] = []rules.Window{{Start: 12*60 + 30, End: 13 * 60}}

	before, err := state.Status(1000, noon)
	if err != nil {
		t.Fatal(err)
	}
	if !before.Allowed || !before.NextChange.Equal(noon.Add(30*time.Minute)) {
		t.Errorf("at 12:00 status %+v, want allowed until 12:30", before)
	}

	during, err := state.Status(1000, noon.Add(40*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if during.Allowed || during.Reason != rules.ReasonDeniedWindow {
		t.Errorf("at 12:40 status %+v, want denied by the window", during)
	}
}

func TestStatusUnmanaged(t *testing.T) {
	captureLogs(t)
	state := statusState(nil)
	state.Users[1001] = &UserState{UsedSeconds: map[string]int64{day: 5000}} // counted, never named
	state.Users[1002] = statusState(nil).Users[1000]
	state.Users[1002].Answer = nil // named once, then dropped

	for _, uid := range []uint32{1001, 1002, 4000} {
		got, err := state.Status(uid, noon)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(UserStatus{}, got); diff != "" {
			t.Errorf("uid %d status differs (-want +got):\n%s", uid, diff)
		}
	}
}

func TestCounterStatusUsesCountedTime(t *testing.T) {
	state := statusState(map[string]int64{day: 600})
	c := newCounterTest(t, noon, state)
	c.setSessions(unlocked(1000))
	c.elapse(5 * time.Minute)

	got, err := c.counter.Status(1000, c.clock.wall)
	if err != nil {
		t.Fatal(err)
	}
	if got.MinutesLeft != 95 {
		t.Errorf("minutes left %d, want 95", got.MinutesLeft)
	}
}
