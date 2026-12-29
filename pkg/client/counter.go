package client

import (
	"context"
	"maps"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

const (
	// refreshInterval re-reads all sessions even without a signal, in case one was missed.
	refreshInterval = 30 * time.Second
	// saveInterval bounds what a crash can lose.
	saveInterval = 30 * time.Second
	// userClass is the logind class of a login by a person; greeters and the like don't count.
	userClass = "user"
)

// Clock gives the wall time, which decides the budget day, and a monotonic time, which decides
// how much time passed. Keeping them apart is why a changed clock adds or removes nothing.
// Go's monotonic clock does not run during suspend, so a suspend adds no time by itself.
type Clock struct {
	Wall func() time.Time
	// Mono is the time since some fixed start and never goes back.
	Mono func() time.Duration
}

// SystemClock is the real clock.
func SystemClock() Clock {
	start := time.Now()
	return Clock{Wall: time.Now, Mono: func() time.Duration { return time.Since(start) }}
}

// Counter counts the time each local user is logged in and not locked, per budget day.
type Counter struct {
	source SessionSource
	clock  Clock
	tick   time.Duration

	state    State
	sessions []Session
	lastMono time.Duration
	// carry is the part of a second not yet added to the state, per uid.
	carry map[uint32]time.Duration
}

// NewCounter continues counting from state. tick is how often Run adds the time passed.
func NewCounter(source SessionSource, clock Clock, state State, tick time.Duration) *Counter {
	return &Counter{
		source:   source,
		clock:    clock,
		tick:     tick,
		state:    state,
		lastMono: clock.Mono(),
		carry:    map[uint32]time.Duration{},
	}
}

// State returns a copy of the counted state.
func (c *Counter) State() State {
	copied := State{Version: c.state.Version, Users: make(map[uint32]*UserState, len(c.state.Users))}
	for uid, user := range c.state.Users {
		copied.Users[uid] = &UserState{Rules: user.Rules, UsedSeconds: maps.Clone(user.UsedSeconds)}
	}
	return copied
}

// Run counts until ctx ends, saving the state to statePath regularly and at the end.
func (c *Counter) Run(ctx context.Context, statePath string) error {
	save := func() {
		if err := SaveState(statePath, c.State()); err != nil {
			log.Error().Err(err).Msg("saving state")
		}
	}
	defer save()

	c.refresh(ctx)
	tick := time.NewTicker(c.tick)
	defer tick.Stop()
	refresh := time.NewTicker(refreshInterval)
	defer refresh.Stop()
	autosave := time.NewTicker(saveInterval)
	defer autosave.Stop()
	for {
		select {
		case <-ctx.Done():
			c.accrue()
			return nil
		case <-tick.C:
			c.accrue()
		case <-c.source.Changed():
			c.refresh(ctx)
		case <-refresh.C:
			c.refresh(ctx)
		case <-autosave.C:
			save()
		}
	}
}

// refresh counts the time up to now with the sessions known so far, then reads them again.
func (c *Counter) refresh(ctx context.Context) {
	c.accrue()
	sessions, err := c.source.Sessions(ctx)
	if err != nil {
		log.Error().Err(err).Msg("listing sessions, keeping the last list")
		return
	}
	c.sessions = sessions
}

// accrue adds the time since the last call to every counting user.
func (c *Counter) accrue() {
	mono := c.clock.Mono()
	elapsed := mono - c.lastMono
	c.lastMono = mono
	// More than a few ticks at once means the process was stalled (SIGSTOP, an overloaded
	// machine), and what happened in between is unknown: count one tick.
	if elapsed > 2*c.tick {
		elapsed = c.tick
	}
	if elapsed <= 0 {
		return
	}

	wall := c.clock.Wall()
	counting := countingUsers(c.sessions)
	// A part of a second does not carry over a gap in use.
	maps.DeleteFunc(c.carry, func(uid uint32, _ time.Duration) bool {
		_, ok := counting[uid]
		return !ok
	})
	for uid := range counting {
		user := c.state.Users[uid]
		if user == nil {
			user = &UserState{}
			c.state.Users[uid] = user
		}
		if user.UsedSeconds == nil {
			user.UsedSeconds = map[string]int64{}
		}
		day := budgetDay(wall, user.Rules, uid)
		c.carry[uid] += elapsed
		whole := c.carry[uid].Truncate(time.Second)
		c.carry[uid] -= whole
		user.UsedSeconds[day] += int64(whole / time.Second)
		pruneBudgetDays(user.UsedSeconds, day)
	}
}

// countingUsers returns the uids that have at least one session counting as use now: on a seat
// the session must be in front and unlocked, without a seat (SSH) it counts while it exists.
// Several sessions of one uid are one login.
func countingUsers(sessions []Session) map[uint32]struct{} {
	users := map[uint32]struct{}{}
	for _, s := range sessions {
		if s.Class == userClass && (s.Seat == "" || (s.Active && !s.LockedHint)) {
			users[s.UID] = struct{}{}
		}
	}
	return users
}

// budgetDay is the budget day now falls in under the user's rules. The budget itself is not
// needed here, so the rule set is empty. Rules that don't validate must never stop the count,
// so they fall back to the defaults: reset at 00:00 in the local time zone.
func budgetDay(now time.Time, userRules UserRules, uid uint32) string {
	status, err := rules.Evaluate(rules.Input{
		Rules: rules.RuleSet{
			ResetMinute:   userRules.ResetMinute,
			BudgetMinutes: make([]int, 7),
			Allowed:       make([][]rules.Window, 7),
			Denied:        make([][]rules.Window, 7),
		},
		Location: userRules.Location(),
		Now:      now,
	})
	if err != nil {
		log.Warn().Err(err).Uint32("uid", uid).Msg("invalid rules, counting with the defaults")
		return now.In(time.Local).Format(time.DateOnly)
	}
	return status.BudgetDay
}

// pruneBudgetDays drops the days before the one preceding the current budget day. Days after
// it stay, so a clock that was set back and then forward again does not lose today's usage.
// Dates sort as text.
func pruneBudgetDays(used map[string]int64, current string) {
	currentDate, err := time.Parse(time.DateOnly, current)
	if err != nil {
		return
	}
	previous := currentDate.AddDate(0, 0, -1).Format(time.DateOnly)
	maps.DeleteFunc(used, func(day string, _ int64) bool { return day < previous })
}
