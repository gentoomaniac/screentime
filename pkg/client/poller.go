package client

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/api/screentime/v1/screentimev1connect"
)

// PendingCommand is an action the parent asked for, to be carried out for a user.
type PendingCommand struct {
	UID     uint32
	Command screentimev1.Command
}

// requestStatesFromProto maps what the server says about a request; an unknown state is not an
// answer.
var requestStatesFromProto = map[screentimev1.RequestState]RequestState{
	screentimev1.RequestState_REQUEST_STATE_PENDING:  RequestPending,
	screentimev1.RequestState_REQUEST_STATE_APPROVED: RequestApproved,
	screentimev1.RequestState_REQUEST_STATE_DENIED:   RequestDenied,
}

// Poller reports the counted time to the server and keeps its answer in the counter's state, see
// design/protocol.md.
type Poller struct {
	counter  *Counter
	service  screentimev1connect.ClientServiceClient
	token    string
	interval time.Duration
	admins   AdminChecker
	info     *screentimev1.SystemInfo

	mu       sync.Mutex
	commands []PendingCommand

	// failing is whether the last poll failed; only pollAndLog touches it.
	failing bool
}

// NewPoller polls the server in config through httpClient, and tells it the computer's info
// in every poll.
func NewPoller(config Config, httpClient *http.Client, counter *Counter, admins AdminChecker, info *screentimev1.SystemInfo) *Poller {
	return &Poller{
		counter:  counter,
		service:  screentimev1connect.NewClientServiceClient(httpClient, config.Server),
		token:    config.Token,
		interval: config.PollInterval,
		admins:   admins,
		info:     info,
	}
}

// Run polls now and then every interval until ctx ends. A failed poll is logged and changes
// nothing: the client goes on with the last answer.
func (p *Poller) Run(ctx context.Context) {
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		p.pollAndLog(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// pollAndLog polls once. A failure is logged as a warning when it starts, an outage that goes on
// only at debug level, and the recovery at info level, so an outage is not a line per poll.
func (p *Poller) pollAndLog(ctx context.Context) {
	err := p.poll(ctx)
	switch {
	case ctx.Err() != nil:
	case err != nil && !p.failing:
		log.Warn().Err(err).Msg("poll failed, going on with the last answer")
	case err != nil:
		log.Debug().Err(err).Msg("poll failed again")
	case p.failing:
		log.Info().Msg("poll works again")
	}
	p.failing = err != nil
}

// TakeCommands returns the commands received since the last call.
func (p *Poller) TakeCommands() []PendingCommand {
	p.mu.Lock()
	defer p.mu.Unlock()
	taken := p.commands
	p.commands = nil
	return taken
}

// poll sends the totals of every budget day in the state, so a day's final total still arrives
// after the rollover while offline, and stores the answer.
func (p *Poller) poll(ctx context.Context) error {
	state := p.counter.State()
	request := &screentimev1.PollRequest{SystemInfo: p.info, AppliedMode: screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST}
	if p.counter.Enforcing() {
		request.AppliedMode = screentimev1.EnforcementMode_ENFORCEMENT_MODE_ARMED
	}
	for _, event := range state.Events {
		request.Events = append(request.Events, event.toProto())
	}
	for _, uid := range slices.Sorted(maps.Keys(state.Users)) {
		user := state.Users[uid]
		open := user.Request
		if open != nil && open.State != RequestPending {
			open = nil
		}
		days := slices.Sorted(maps.Keys(user.UsedSeconds))
		if len(days) == 0 {
			// Nothing counted, but a request still needs a budget day to ride on.
			if open == nil || user.Answer == nil {
				continue
			}
			days = []string{user.Answer.BudgetDay}
		}
		isAdmin := p.admins.IsAdmin(ctx, uid)
		for _, day := range days {
			request.Logins = append(request.Logins, &screentimev1.LoginReport{
				Uid:             uid,
				BudgetDay:       day,
				UsedMinutes:     uint32(max(0, user.UsedSeconds[day]/60)),
				OvertimeMinutes: uint32(max(0, user.OvertimeSeconds[day]/60)),
				IsAdmin:         isAdmin,
				Hours:           hourUsages(user.HourSeconds[day]),
			})
		}
		// The open request rides on the newest day's report, and is repeated until answered.
		if open != nil {
			request.Logins[len(request.Logins)-1].OpenRequest = &screentimev1.TimeRequest{
				Id:          open.ID,
				SpanMinutes: uint32(open.SpanMinutes),
				Note:        open.Note,
				Made:        timestamppb.New(open.Made),
			}
		}
	}

	req := connect.NewRequest(request)
	req.Header().Set("Authorization", "Bearer "+p.token)
	response, err := p.service.Poll(ctx, req)
	if err != nil {
		return fmt.Errorf("poll: %w", err)
	}
	p.store(state, response.Msg)
	return nil
}

// store takes the mode and the acknowledged events from the response, then keeps the answer of each user in it that is valid, and marks the users it lacks
// unmanaged. An answer that doesn't validate leaves the old one in force.
func (p *Poller) store(before State, response *screentimev1.PollResponse) {
	switch response.Mode {
	case screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST:
		p.counter.SetMode(ModeTest)
	case screentimev1.EnforcementMode_ENFORCEMENT_MODE_ARMED:
		p.counter.SetMode(ModeArmed)
	default:
		// A server older than test mode: its computers have always enforced.
		p.counter.SetModeIfUnset(ModeArmed)
	}
	p.counter.AckEvents(response.AckedEventSeq)
	if _, err := time.LoadLocation(response.TimeZone); err != nil {
		log.Error().Err(err).Str("time_zone", response.TimeZone).Msg("answer has an unknown time zone, ignoring it")
		return
	}
	for uid, login := range response.Logins {
		for _, command := range login.GetPendingCommands() {
			if command != screentimev1.Command_COMMAND_UNSPECIFIED {
				p.queue(PendingCommand{UID: uid, Command: command})
			}
		}
		if answered := login.GetRequestAnswer(); answered != nil {
			p.counter.AnswerRequest(uid, answered.Id, requestStatesFromProto[answered.State], int(answered.GrantedMinutes))
		}
		answer, err := answerFromProto(login, response.ServerTime.AsTime())
		if err != nil {
			log.Error().Err(err).Uint32("uid", uid).Msg("invalid rules in the answer, keeping the old ones")
			continue
		}
		// The answer's minutes left are as of the totals in the request, not of what has been
		// counted while the poll was under way.
		if reported := before.Users[uid]; reported != nil {
			answer.UsedSecondsAtAnswer = reported.UsedSeconds[answer.BudgetDay]
		}
		p.counter.SetAnswer(uid, response.TimeZone, answer)
	}
	for uid, user := range before.Users {
		if _, named := response.Logins[uid]; !named && user.Answer != nil {
			log.Info().Uint32("uid", uid).Msg("server no longer names the user, not limiting it")
			p.counter.ClearAnswer(uid)
		}
	}
}

func (p *Poller) queue(command PendingCommand) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commands = append(p.commands, command)
}

// hourUsages lists the hours with at least one whole minute used.
func hourUsages(seconds [24]int64) []*screentimev1.HourUsage {
	var hours []*screentimev1.HourUsage
	for hour, s := range seconds {
		if s >= 60 {
			hours = append(hours, &screentimev1.HourUsage{Hour: uint32(hour), Minutes: uint32(s / 60)})
		}
	}
	return hours
}
