package client

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
)

const noticeTitle = "Screen time"

// StateSource gives the counted state with the server's last answers, and takes note of what the
// enforcer told the user; Counter is one.
type StateSource interface {
	State() State
	// Enforcing is false in test mode, where nothing is done to the sessions.
	Enforcing() bool
	// RecordEvent queues an action for the server's log of what happened.
	RecordEvent(uid uint32, kind EventKind, simulated bool, text string)
	MarkRequestNotified(uid uint32, id string)
}

// Enforcer warns, locks and logs out the managed users as design/client.md describes. Users the
// server gave no rules for are never touched.
type Enforcer struct {
	sessions SessionSource
	state    StateSource
	// takeCommands returns the parent's commands since the last call; nil if nothing is polled.
	takeCommands func() []PendingCommand
	actions      Actions
	clock        Clock
	tick         time.Duration
	// testMode is whether this pass only logs what it would do; set at the start of each pass.
	testMode bool

	// The following live in memory only: after a restart the warnings may come again and the
	// grace period starts anew.
	warned map[uint32]*warnedThresholds
	// outOfTime has the users that are not allowed, with or without a session: the grace period
	// belongs to the user and the budget day, not to a login.
	outOfTime map[uint32]*outOfTime
}

// outOfTime is what is remembered of a user who ran out of time.
type outOfTime struct {
	budgetDay string
	// since is the monotonic time the user was first seen not allowed.
	since time.Duration
	// noticed are the sessions that were told, so a new login gets its own notice.
	noticed map[string]bool
	// locked are the sessions whose first lock was logged, so a session that stays unlocked
	// doesn't log every tick.
	locked map[string]bool
	// terminated is the same for logging out: in test mode the session stays and would be
	// ended again every tick.
	terminated map[string]bool
}

// warnedThresholds are the warning minutes already sent on one budget day.
type warnedThresholds struct {
	budgetDay string
	sent      map[int]bool
}

// NewEnforcer checks every tick.
func NewEnforcer(sessions SessionSource, state StateSource, takeCommands func() []PendingCommand, actions Actions, clock Clock, tick time.Duration) *Enforcer {
	return &Enforcer{
		sessions:     sessions,
		state:        state,
		takeCommands: takeCommands,
		actions:      actions,
		clock:        clock,
		tick:         tick,
		warned:       map[uint32]*warnedThresholds{},
		outOfTime:    map[uint32]*outOfTime{},
	}
}

// Run enforces until ctx ends.
func (e *Enforcer) Run(ctx context.Context) {
	ticker := time.NewTicker(e.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.enforce(ctx)
		}
	}
}

// enforce does what the commands and the limits ask for, once.
func (e *Enforcer) enforce(ctx context.Context) {
	if testMode := !e.state.Enforcing(); testMode != e.testMode {
		// What was only simulated was never told or done: a change of mode starts afresh, with a new
		// grace period, as a restart of the client does.
		clear(e.warned)
		clear(e.outOfTime)
		e.testMode = testMode
	}
	sessions, err := e.sessions.Sessions(ctx)
	if err != nil {
		log.Error().Err(err).Msg("listing sessions to enforce the limits, trying again next tick")
		return
	}
	byUID := sessionsByUID(sessions)
	// A user that is gone starts afresh when it comes back.
	maps.DeleteFunc(e.warned, func(uid uint32, _ *warnedThresholds) bool { return byUID[uid] == nil })

	state := e.state.State()
	if e.takeCommands != nil {
		for _, command := range e.takeCommands() {
			e.carryOut(ctx, command, byUID, state)
		}
	}

	// Users out of time are looked at without a session too, to know when their mark can go.
	uids := slices.Collect(maps.Keys(byUID))
	for uid := range e.outOfTime {
		if byUID[uid] == nil {
			uids = append(uids, uid)
		}
	}
	slices.Sort(uids)
	for _, uid := range uids {
		e.enforceUser(ctx, uid, byUID[uid], state)
		e.tellRequestOutcome(ctx, uid, byUID[uid], state)
	}
}

// tellRequestOutcome tells a user who is logged in how the parent answered their request, once:
// an answer that comes while nobody is logged in waits for the next login.
func (e *Enforcer) tellRequestOutcome(ctx context.Context, uid uint32, sessions []Session, state State) {
	user := state.Users[uid]
	if len(sessions) == 0 || user == nil || user.Request == nil || user.Request.State == RequestPending || user.Request.Notified {
		return
	}
	e.notify(ctx, uid, sessions, Notice{Body: user.Request.outcomeMessage()})
	e.state.MarkRequestNotified(uid, user.Request.ID)
}

// sessionsByUID groups the sessions of logged-in people, in the order of their ids.
func sessionsByUID(sessions []Session) map[uint32][]Session {
	byUID := map[uint32][]Session{}
	for _, s := range sessions {
		if s.Class == userClass {
			byUID[s.UID] = append(byUID[s.UID], s)
		}
	}
	for _, list := range byUID {
		slices.SortFunc(list, func(a, b Session) int { return strings.Compare(a.ID, b.ID) })
	}
	return byUID
}

// carryOut does one command of the parent. Locking is not a limit: the child may unlock again
// if there is time left. Logging out removes the user's sessions from byUID. Only managed users
// are touched, whatever the command says.
func (e *Enforcer) carryOut(ctx context.Context, command PendingCommand, byUID map[uint32][]Session, state State) {
	if status, err := state.Status(command.UID, e.clock.Wall()); err != nil || !status.Managed {
		log.Debug().Err(err).Uint32("uid", command.UID).Str("command", command.Command.String()).Msg("ignoring command for a user that is not managed")
		return
	}
	switch command.Command {
	case screentimev1.Command_COMMAND_LOCK_NOW:
		e.lock(ctx, command.UID, byUID[command.UID], nil, "Lock now from the parents")
	case screentimev1.Command_COMMAND_LOG_OUT_NOW:
		if len(byUID[command.UID]) == 0 {
			log.Debug().Uint32("uid", command.UID).Msg("log out command, but the user has no session")
		}
		e.terminate(ctx, command.UID, byUID[command.UID], nil, "Log out now from the parents")
		delete(byUID, command.UID)
	default:
		log.Warn().Str("command", command.Command.String()).Uint32("uid", command.UID).Msg("ignoring unknown command")
	}
}

func (e *Enforcer) enforceUser(ctx context.Context, uid uint32, sessions []Session, state State) {
	now, mono := e.clock.Wall(), e.clock.Mono()
	status, err := state.Status(uid, now)
	if err != nil {
		log.Error().Err(err).Uint32("uid", uid).Msg("can't work out the status, not enforcing")
		return
	}
	if !status.Managed {
		delete(e.warned, uid)
		delete(e.outOfTime, uid)
		return
	}
	if status.Allowed {
		delete(e.outOfTime, uid)
		if len(sessions) > 0 {
			e.warn(ctx, uid, sessions, status, state, now)
		}
		return
	}

	out := e.outOfTime[uid]
	if out != nil && out.budgetDay != status.BudgetDay {
		out = nil // a new budget day, a new grace period
	}
	if out == nil {
		out = &outOfTime{budgetDay: status.BudgetDay, since: mono, noticed: map[string]bool{}, locked: map[string]bool{}, terminated: map[string]bool{}}
		e.outOfTime[uid] = out
		log.Info().Uint32("uid", uid).Str("reason", string(status.Reason)).Msg("out of time")
	}
	// Also locks again a session the user unlocked during the grace period.
	e.lock(ctx, uid, sessions, out, reasonText(status.Reason))

	answer := state.Users[uid].Answer
	left := time.Duration(answer.GraceMinutes)*time.Minute - (mono - out.since)
	// A session that can't be locked is always ended once the grace period is over; a lockable
	// one only if the parent turned that on, otherwise it stays locked.
	endsAfterGrace := func(s Session) bool { return answer.LogoutAfterGrace || !lockable(s) }
	var ending, staying []Session
	for _, s := range sessions {
		if out.noticed[s.ID] {
			continue
		}
		out.noticed[s.ID] = true
		if endsAfterGrace(s) {
			ending = append(ending, s)
		} else {
			staying = append(staying, s)
		}
	}
	if len(ending) > 0 {
		notice := "Screen time is over. You are being logged out."
		if left > 0 {
			notice = fmt.Sprintf("Screen time is over. You will be logged out in %s.", minutes(int((left+time.Minute-1)/time.Minute)))
		}
		e.notify(ctx, uid, ending, Notice{Body: notice, Critical: true})
	}
	if len(staying) > 0 {
		e.notify(ctx, uid, staying, Notice{Body: "Screen time is over. The screen stays locked.", Critical: true})
	}
	if left <= 0 {
		e.terminate(ctx, uid, slices.DeleteFunc(slices.Clone(sessions), func(s Session) bool { return !endsAfterGrace(s) }), out, "grace period over, "+reasonText(status.Reason))
	}
}

// warn sends the warning for the nearest end of use (the budget running out or a window
// closing) once per threshold and budget day. If several thresholds were passed at once, only
// the lowest is sent.
func (e *Enforcer) warn(ctx context.Context, uid uint32, sessions []Session, status UserStatus, state State, now time.Time) {
	left := status.MinutesLeft
	message := fmt.Sprintf("%s of screen time left", minutes(left))
	if closesAt, ok := windowClosesAt(uid, status, state); ok {
		if untilClose := int((closesAt.Sub(now) + time.Minute - 1) / time.Minute); untilClose < left {
			left = untilClose
			message = "Screen time ends at " + closesAt.In(state.Users[uid].Rules.Location()).Format("15:04")
		}
	}

	due := -1
	for _, threshold := range state.Users[uid].Answer.WarningMinutes {
		if threshold >= left && (due < 0 || threshold < due) {
			due = threshold
		}
	}
	if due < 0 {
		return
	}
	warned := e.warned[uid]
	if warned == nil || warned.budgetDay != status.BudgetDay {
		warned = &warnedThresholds{budgetDay: status.BudgetDay, sent: map[int]bool{}}
		e.warned[uid] = warned
	}
	if warned.sent[due] {
		return
	}
	for _, threshold := range state.Users[uid].Answer.WarningMinutes {
		if threshold >= due {
			warned.sent[threshold] = true
		}
	}
	e.notify(ctx, uid, sessions, Notice{Body: message, AskForTime: true})
}

// maxChangesLooked is how many changes windowClosesAt steps over while looking for the end of use.
const maxChangesLooked = 8

// windowClosesAt tells whether use ends at a coming change because a window closes (or a grant
// that was lifting it ends), rather than the budget running out (which the minutes left already
// tell) or a new budget day starting. Changes that leave use allowed, such as another window
// opening or a window closing under a grant, are stepped over.
func windowClosesAt(uid uint32, status UserStatus, state State) (time.Time, bool) {
	changeAt := status.NextChange
	for range maxChangesLooked {
		after, err := state.Status(uid, changeAt)
		if err != nil {
			return time.Time{}, false
		}
		if !after.Allowed {
			return changeAt, after.Reason == rules.ReasonDeniedWindow || after.Reason == rules.ReasonOutsideAllowedWindow
		}
		changeAt = after.NextChange
	}
	return time.Time{}, false
}

// lockable tells whether logind can lock the session: not a session without a seat (SSH) nor a
// text console, which have no screen locker. A terminal inside the desktop is no session of its
// own, so it is locked and ended with the desktop session.
func lockable(s Session) bool { return s.Seat != "" && s.Type != "tty" }

// lock locks the lockable sessions that are not locked, and records why for the parents. With
// out, the first lock of a session in that out-of-time period is logged at info and recorded;
// repeats are logged at debug only. A command has no period and is always logged and recorded.
func (e *Enforcer) lock(ctx context.Context, uid uint32, sessions []Session, out *outOfTime, why string) {
	for _, s := range sessions {
		if !lockable(s) || s.LockedHint {
			continue
		}
		first := out == nil || !out.locked[s.ID]
		event := log.Info()
		if !first {
			event = log.Debug()
		}
		if e.testMode {
			event.Uint32("uid", uid).Str("session", s.ID).Msg("test mode: would lock session")
		} else {
			event.Uint32("uid", uid).Str("session", s.ID).Msg("locking session")
			if err := e.actions.LockSession(ctx, s.ID); err != nil {
				log.Error().Err(err).Uint32("uid", uid).Msg("locking session failed")
				continue
			}
		}
		// Only what was done counts as the period's first lock: a failed one is tried, and recorded,
		// again.
		if out != nil {
			out.locked[s.ID] = true
		}
		if first {
			e.record(uid, EventLock, why)
		}
	}
}

// terminate logs the sessions out and records why. With out, a session is recorded once per
// out-of-time period, and in test mode, where it is still there on the next tick, also logged
// once. An armed client tries again until the session is gone.
func (e *Enforcer) terminate(ctx context.Context, uid uint32, sessions []Session, out *outOfTime, why string) {
	for _, s := range sessions {
		first := out == nil || !out.terminated[s.ID]
		if e.testMode {
			if !first {
				continue
			}
			log.Info().Uint32("uid", uid).Str("session", s.ID).Msg("test mode: would log out session")
		} else {
			log.Info().Uint32("uid", uid).Str("session", s.ID).Msg("logging out session")
			if err := e.actions.TerminateSession(ctx, s.ID); err != nil {
				log.Error().Err(err).Uint32("uid", uid).Msg("logging out session failed")
				continue
			}
		}
		if out != nil {
			out.terminated[s.ID] = true
		}
		if first {
			e.record(uid, EventLogout, why)
		}
	}
}

// notify tells the user in every way a session can be reached: one desktop notification if any
// session is graphical, a terminal message for the others. Failures are logged and never stop
// enforcement.
func (e *Enforcer) notify(ctx context.Context, uid uint32, sessions []Session, notice Notice) {
	desktop := false
	for _, s := range sessions {
		switch {
		case isGraphical(s):
			desktop = true
		case s.TTY != "":
			if e.testMode {
				log.Info().Uint32("uid", uid).Str("session", s.ID).Str("message", notice.Body).Msg("test mode: would write terminal message")
			} else if err := e.actions.WriteTTY(s.TTY, "\r\nscreentime: "+notice.Body+"\r\n"); err != nil {
				log.Warn().Err(err).Uint32("uid", uid).Str("session", s.ID).Msg("terminal message failed")
				continue
			}
			e.record(uid, EventTerminal, notice.Body)
		}
	}
	if desktop {
		if e.testMode {
			log.Info().Uint32("uid", uid).Str("message", notice.Body).Msg("test mode: would show desktop notification")
		} else {
			notice.Title = noticeTitle
			if err := e.actions.NotifyDesktop(ctx, uid, notice); err != nil {
				log.Warn().Err(err).Uint32("uid", uid).Msg("desktop notification failed")
				return
			}
		}
		e.record(uid, EventNotify, notice.Body)
	}
}

// record queues an action for the server: a real one in armed mode, a simulated one in test mode.
func (e *Enforcer) record(uid uint32, kind EventKind, text string) {
	e.state.RecordEvent(uid, kind, e.testMode, text)
}

func isGraphical(s Session) bool {
	return s.Type == "x11" || s.Type == "wayland" || s.Type == "mir"
}

func minutes(n int) string {
	if n == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}
