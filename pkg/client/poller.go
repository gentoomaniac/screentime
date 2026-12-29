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

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/api/screentime/v1/screentimev1connect"
)

// PendingCommand is an action the parent asked for, to be carried out for a user.
type PendingCommand struct {
	UID     uint32
	Command screentimev1.Command
}

// Poller reports the counted time to the server and keeps its answer in the counter's state, see
// design/protocol.md.
type Poller struct {
	counter  *Counter
	service  screentimev1connect.ClientServiceClient
	token    string
	interval time.Duration
	admins   AdminChecker

	mu       sync.Mutex
	commands []PendingCommand

	// failing is whether the last poll failed; only pollAndLog touches it.
	failing bool
}

// NewPoller polls the server in config through httpClient.
func NewPoller(config Config, httpClient *http.Client, counter *Counter, admins AdminChecker) *Poller {
	return &Poller{
		counter:  counter,
		service:  screentimev1connect.NewClientServiceClient(httpClient, config.Server),
		token:    config.Token,
		interval: config.PollInterval,
		admins:   admins,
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
	request := &screentimev1.PollRequest{}
	for _, uid := range slices.Sorted(maps.Keys(state.Users)) {
		used := state.Users[uid].UsedSeconds
		if len(used) == 0 {
			continue
		}
		isAdmin := p.admins.IsAdmin(ctx, uid)
		for _, day := range slices.Sorted(maps.Keys(used)) {
			request.Logins = append(request.Logins, &screentimev1.LoginReport{
				Uid:             uid,
				BudgetDay:       day,
				UsedMinutes:     uint32(max(0, used[day]/60)),
				OvertimeMinutes: uint32(max(0, state.Users[uid].OvertimeSeconds[day]/60)),
				IsAdmin:         isAdmin,
			})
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

// store keeps the answer of each user in it that is valid, and marks the users it lacks
// unmanaged. An answer that doesn't validate leaves the old one in force.
func (p *Poller) store(before State, response *screentimev1.PollResponse) {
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
