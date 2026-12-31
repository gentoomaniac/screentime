package client

import (
	"context"
	"maps"
	"slices"
	"sync"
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
	// secondsPerHour caps what one slot of the hourly use holds.
	secondsPerHour = 3600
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

// Counter counts the time each local user is logged in and not locked, per budget day, and how
// much of it came while the user was not allowed to be used.
type Counter struct {
	source SessionSource
	clock  Clock
	tick   time.Duration

	// mu guards state, which the poller reads and changes while Run counts.
	mu    sync.Mutex
	state State
	// forceTest keeps the client in test mode whatever the server says (--dry-run).
	forceTest bool
	sessions  []Session
	lastMono  time.Duration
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

// State returns a copy of the counted state. Answers and requests are never changed once
// stored, only replaced, so copies share them.
func (c *Counter) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	copied := State{Version: c.state.Version, Mode: c.state.Mode, Events: slices.Clone(c.state.Events), LastEventSeq: c.state.LastEventSeq, Users: make(map[uint32]*UserState, len(c.state.Users))}
	for uid, user := range c.state.Users {
		copied.Users[uid] = &UserState{Rules: user.Rules, UsedSeconds: maps.Clone(user.UsedSeconds), OvertimeSeconds: maps.Clone(user.OvertimeSeconds), HourSeconds: maps.Clone(user.HourSeconds), Answer: user.Answer, Request: user.Request}
	}
	return copied
}

// ForceTestMode keeps the counter in test mode whatever the server says; the state file still
// keeps the server's mode.
func (c *Counter) ForceTestMode() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forceTest = true
}

// Enforcing tells whether the client really locks and refuses logins now.
func (c *Counter) Enforcing() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.forceTest && c.state.Enforcing()
}

// SetMode stores the mode the server chose.
func (c *Counter) SetMode(mode Mode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Mode = mode
}

// SetModeIfUnset stores mode only if the server never named one.
func (c *Counter) SetModeIfUnset(mode Mode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Mode == "" {
		c.state.Mode = mode
	}
}

// RecordEvent queues something the client did, or in test mode only simulated, for the server.
func (c *Counter) RecordEvent(uid uint32, kind EventKind, simulated bool, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.addEvent(Event{Time: c.clock.Wall(), UID: uid, Kind: kind, Simulated: simulated, Text: text})
}

// AckEvents drops the events up to seq, which the server has stored.
func (c *Counter) AckEvents(seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.ackEvents(seq)
}

// SetAnswer stores the server's answer for uid, with the time zone it was given in.
func (c *Counter) SetAnswer(uid uint32, timeZone string, answer Answer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	user := c.user(uid)
	user.Answer = &answer
	user.Rules = UserRules{ResetMinute: answer.Rules.ResetMinute, TimeZone: timeZone}
}

// SetRequest makes request the user's latest, replacing the one before.
func (c *Counter) SetRequest(uid uint32, request Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.user(uid).Request = &request
}

// AnswerRequest records the parent's answer to the user's request with the given id, once: an
// answer for another request, an answered one or a state that is no answer is ignored.
// grantedMinutes is the span of the grant, 0 for the rest of the day.
func (c *Counter) AnswerRequest(uid uint32, id string, state RequestState, grantedMinutes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	user := c.state.Users[uid]
	if user == nil || user.Request == nil || user.Request.ID != id || user.Request.State != RequestPending {
		return
	}
	if state != RequestApproved && state != RequestDenied {
		return
	}
	answered := *user.Request
	answered.State, answered.GrantedMinutes = state, grantedMinutes
	user.Request = &answered
}

// MarkRequestNotified records that the user was told how the request with the given id ended.
func (c *Counter) MarkRequestNotified(uid uint32, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if user := c.state.Users[uid]; user != nil && user.Request != nil && user.Request.ID == id {
		notified := *user.Request
		notified.Notified = true
		user.Request = &notified
	}
}

// Report is State.Report for the counted state.
func (c *Counter) Report(uid uint32, now time.Time) (StatusReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.Report(uid, now)
}

// ClearAnswer makes uid unmanaged: no limits until an answer includes it again.
func (c *Counter) ClearAnswer(uid uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if user := c.state.Users[uid]; user != nil {
		user.Answer = nil
	}
}

// user returns the state of uid, adding it if the user is new. The caller holds mu.
func (c *Counter) user(uid uint32) *UserState {
	user := c.state.Users[uid]
	if user == nil {
		user = &UserState{}
		c.state.Users[uid] = user
	}
	if user.UsedSeconds == nil {
		user.UsedSeconds = map[string]int64{}
	}
	return user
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
	c.mu.Lock()
	defer c.mu.Unlock()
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
	// A tick belongs to the moment it ends at, so a grant that has just ended counts the whole
	// tick, and one that has just come in, none of the one before.
	maps.DeleteFunc(counting, func(uid uint32, _ struct{}) bool {
		user := c.state.Users[uid]
		return user != nil && user.Answer != nil && wall.Before(user.Answer.Grant.Until) && !user.Answer.Grant.Counts
	})
	// A part of a second does not carry over a gap in use.
	maps.DeleteFunc(c.carry, func(uid uint32, _ time.Duration) bool {
		_, ok := counting[uid]
		return !ok
	})
	for uid := range counting {
		user := c.user(uid)
		day := budgetDay(wall, user.Rules, uid)
		c.carry[uid] += elapsed
		whole := c.carry[uid].Truncate(time.Second)
		c.carry[uid] -= whole
		seconds := int64(whole / time.Second)
		// Judged before the seconds are added, so the tick that uses up the last minute is not overtime.
		// A status that can't be worked out is not held against the user.
		if status, err := c.state.Status(uid, wall); err == nil && status.Managed && !status.Allowed && seconds > 0 {
			if user.OvertimeSeconds == nil {
				user.OvertimeSeconds = map[string]int64{}
			}
			user.OvertimeSeconds[day] += seconds
		}
		user.UsedSeconds[day] += seconds
		if seconds > 0 {
			if user.HourSeconds == nil {
				user.HourSeconds = map[string][24]int64{}
			}
			hours := user.HourSeconds[day]
			// The hour that repeats when the clocks go back is counted twice into one slot: an
			// hour holds at most 3600 s, or the server would refuse the report.
			hour := wall.In(user.Rules.Location()).Hour()
			hours[hour] = min(hours[hour]+seconds, secondsPerHour)
			user.HourSeconds[day] = hours
		}
		pruneBudgetDays(user.UsedSeconds, day)
		pruneBudgetDays(user.OvertimeSeconds, day)
		pruneBudgetDays(user.HourSeconds, day)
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
func pruneBudgetDays[V any](used map[string]V, current string) {
	currentDate, err := time.Parse(time.DateOnly, current)
	if err != nil {
		return
	}
	previous := currentDate.AddDate(0, 0, -1).Format(time.DateOnly)
	maps.DeleteFunc(used, func(day string, _ V) bool { return day < previous })
}
