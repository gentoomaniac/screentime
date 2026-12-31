package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// ClientService implements the Connect service the clients call.
type ClientService struct {
	Store    *store.Store
	Location *time.Location
	Now      func() time.Time
	// Pusher tells the parents' devices about new time requests.
	Pusher *Pusher
}

// Poll stores what the computer reported and answers with the rules and state of each login
// linked on it, all in one transaction so the pending commands are handed out exactly once.
func (c *ClientService) Poll(ctx context.Context, req *connect.Request[screentimev1.PollRequest]) (*connect.Response[screentimev1.PollResponse], error) {
	token, ok := strings.CutPrefix(req.Header().Get("Authorization"), "Bearer ")
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing bearer token"))
	}
	now := c.Now()

	response := &screentimev1.PollResponse{
		TimeZone:   c.Location.String(),
		ServerTime: timestamppb.New(now),
		Logins:     map[uint32]*screentimev1.LoginState{},
	}
	var asked []requestAsked
	err := c.Store.InTx(ctx, func(tx *store.Tx) error {
		computer, err := tx.ComputerByToken(token)
		if errors.Is(err, store.ErrNotFound) {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("unknown token"))
		} else if err != nil {
			return err
		}
		if err := tx.RecordPoll(computer, systemInfoFromPoll(req.Msg.SystemInfo, now), appliedModesFromProto[req.Msg.AppliedMode], now); err != nil {
			return err
		}
		if err := tx.AddEvents(computer.ID, eventsFromPoll(req.Msg.Events, now)); err != nil {
			return err
		}
		acked, err := tx.LastEventSeq(computer.ID)
		if err != nil {
			return err
		}
		response.AckedEventSeq = uint64(acked)
		response.Mode = screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST
		if computer.Armed {
			response.Mode = screentimev1.EnforcementMode_ENFORCEMENT_MODE_ARMED
		}
		logins, err := tx.LoginsOfComputer(computer.ID)
		if err != nil {
			return err
		}

		statistics := statisticsOfChildren{}
		for _, report := range req.Msg.Logins {
			index := slices.IndexFunc(logins, func(login store.Login) bool { return login.UID == report.Uid })
			if index < 0 {
				continue
			}
			if _, err := time.Parse(time.DateOnly, report.BudgetDay); err != nil {
				return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("uid %d: budget day %q: %w", report.Uid, report.BudgetDay, err))
			}
			err := tx.RecordReport(logins[index].ID, report.BudgetDay, int(report.UsedMinutes), int(report.OvertimeMinutes), report.IsAdmin, now)
			if err != nil {
				return err
			}
			if err := recordHours(tx, statistics, logins[index], report); err != nil {
				return err
			}
			if report.OpenRequest != nil {
				stored, err := offerRequest(tx, logins[index].ChildID, report.Uid, report.OpenRequest, now)
				if err != nil {
					return err
				}
				if stored {
					child, err := tx.ChildByID(logins[index].ChildID)
					if err != nil {
						return err
					}
					asked = append(asked, requestAsked{child: child, request: report.OpenRequest})
				}
			}
		}

		for _, login := range logins {
			state, err := c.loginState(tx, login, now)
			if err != nil {
				return err
			}
			response.Logins[login.UID] = state
		}
		return nil
	})
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		return nil, err
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	// Only now that the transaction has committed: a push for a request that was rolled back would
	// send the parent to one that doesn't exist.
	for _, ask := range asked {
		c.Pusher.Notify(store.PushKindRequests, ask.message())
	}
	return connect.NewResponse(response), nil
}

// requestAsked is a request that Poll stored as new.
type requestAsked struct {
	child   store.Child
	request *screentimev1.TimeRequest
}

// message is the push for the parents: "Anna asks for 1 hour", the note below it, and a tap opens
// the child's page with the approval form.
func (a requestAsked) message() PushMessage {
	return PushMessage{
		Title: fmt.Sprintf("%s asks for %s", a.child.Name, spanLabel(int(a.request.SpanMinutes))),
		Body:  a.request.Note,
		Tag:   fmt.Sprintf("request-%d-%s", a.child.ID, a.request.Id),
		URL:   fmt.Sprintf("/children/%d?approve=%s", a.child.ID, url.QueryEscape(a.request.Id)),
	}
}

func (c *ClientService) loginState(tx *store.Tx, login store.Login, now time.Time) (*screentimev1.LoginState, error) {
	child, err := tx.ChildByID(login.ChildID)
	if err != nil {
		return nil, err
	}
	input, status, err := budgetStatus(tx, child, login, c.Location, now)
	if err != nil {
		return nil, err
	}

	commands, err := tx.TakeCommands(login.ID)
	if err != nil {
		return nil, err
	}

	var u32 uint32Converter
	state := &screentimev1.LoginState{
		ResetMinute:      u32.of(input.Rules.ResetMinute),
		MinutesLeft:      u32.of(status.MinutesLeft),
		GraceMinutes:     u32.of(child.GraceMinutes),
		LogoutAfterGrace: child.LogoutAfterGrace,
		PendingCommands:  commands,
		BudgetDay:        status.BudgetDay,
	}
	for _, minutes := range input.Rules.BudgetMinutes {
		state.BudgetMinutes = append(state.BudgetMinutes, u32.of(minutes))
	}
	for _, minutes := range child.WarningMinutes {
		state.WarningMinutes = append(state.WarningMinutes, u32.of(minutes))
	}
	for weekday := range input.Rules.Allowed {
		state.Windows = append(state.Windows, &screentimev1.DayWindows{
			Allowed: windowsToProto(&u32, input.Rules.Allowed[weekday]),
			Denied:  windowsToProto(&u32, input.Rules.Denied[weekday]),
		})
	}
	request, found, err := tx.Request(child.ID, now)
	if err != nil {
		return nil, err
	}
	if found {
		state.RequestAnswer = &screentimev1.RequestAnswer{
			Id:             request.ID,
			State:          requestStatesToProto[request.State],
			GrantedMinutes: u32.of(request.GrantedMinutes),
		}
	}
	if status.GrantActive {
		state.GrantUntil = timestamppb.New(input.Grant.Until)
		state.GrantCounts = input.Grant.Counts
	}
	if u32.err != nil {
		return nil, fmt.Errorf("child %q: %w", child.Name, u32.err)
	}
	return state, nil
}

var requestStatesToProto = map[store.RequestState]screentimev1.RequestState{
	store.RequestPending:  screentimev1.RequestState_REQUEST_STATE_PENDING,
	store.RequestApproved: screentimev1.RequestState_REQUEST_STATE_APPROVED,
	store.RequestDenied:   screentimev1.RequestState_REQUEST_STATE_DENIED,
}

// statisticsOfChildren is whether each child, by id, has statistics on, read once per poll.
type statisticsOfChildren map[int64]bool

// recordHours stores the report's minutes per hour, unless the login's child has statistics off.
func recordHours(tx *store.Tx, statistics statisticsOfChildren, login store.Login, report *screentimev1.LoginReport) error {
	on, known := statistics[login.ChildID]
	if !known {
		child, err := tx.ChildByID(login.ChildID)
		if err != nil {
			return err
		}
		on = child.Statistics
		statistics[login.ChildID] = on
	}
	if !on {
		return nil
	}
	return tx.RecordHours(login.ID, report.BudgetDay, hourMinutes(report))
}

// hourMinutes is the report's minutes per hour. The hourly use is only for the statistics, so it
// never fails a poll: an hour that doesn't exist is dropped and more than 60 minutes (a client
// that counted the repeated hour of a clock change twice) are cut to 60.
func hourMinutes(report *screentimev1.LoginReport) map[int]int {
	hours := map[int]int{}
	for _, usage := range report.Hours {
		if usage.Hour > 23 {
			log.Debug().Uint32("uid", report.Uid).Uint32("hour", usage.Hour).Msg("ignoring an hour that does not exist")
			continue
		}
		if usage.Minutes > 60 {
			log.Debug().Uint32("uid", report.Uid).Uint32("hour", usage.Hour).Uint32("minutes", usage.Minutes).Msg("cutting an hour to 60 minutes")
		}
		hours[int(usage.Hour)] = max(hours[int(usage.Hour)], int(min(usage.Minutes, 60)))
	}
	return hours
}

// offerRequest checks a login's open request and stores it as its child's current one, and says
// whether it was new.
func offerRequest(tx *store.Tx, childID int64, uid uint32, request *screentimev1.TimeRequest, now time.Time) (bool, error) {
	if err := validateRequest(request); err != nil {
		return false, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("uid %d: request: %w", uid, err))
	}
	return tx.OfferRequest(childID, store.TimeRequest{
		ID:          request.Id,
		SpanMinutes: int(request.SpanMinutes),
		Note:        request.Note,
		Made:        request.Made.AsTime(),
	}, now)
}

const (
	maxRequestIDBytes  = 64
	maxRequestNoteRune = 200
)

// requestSpans are the spans a request may ask for, in minutes; 0 is the rest of the budget day.
var requestSpans = []int{15, 30, 60, 120, 180, 0}

// validateRequest refuses what the client's socket would not have let through, as the note is
// shown on a web page and the id is a key.
func validateRequest(request *screentimev1.TimeRequest) error {
	switch {
	case request.Id == "" || len(request.Id) > maxRequestIDBytes || strings.ContainsFunc(request.Id, func(r rune) bool { return r <= ' ' || r > '~' }):
		return errors.New("id is empty, too long or not plain ASCII")
	case !slices.Contains(requestSpans, int(request.SpanMinutes)):
		return fmt.Errorf("span %d is not one of %v", request.SpanMinutes, requestSpans)
	case utf8.RuneCountInString(request.Note) > maxRequestNoteRune:
		return fmt.Errorf("note is longer than %d characters", maxRequestNoteRune)
	case !utf8.ValidString(request.Note) || strings.ContainsFunc(request.Note, func(r rune) bool { return !unicode.IsPrint(r) }):
		return errors.New("note has characters that can't be shown")
	case request.Made == nil:
		return errors.New("no time made")
	}
	return nil
}

// budgetStatus is the answer of the rules for a login of the child at now, with what its budget
// has used so far, the minutes the parent added and the child's active grant. The web page shows
// the same numbers.
func budgetStatus(tx *store.Tx, child store.Child, login store.Login, location *time.Location, now time.Time) (rules.Input, rules.Status, error) {
	input := rules.Input{Rules: child.Rules, Location: location, Now: now}
	if login.OwnBudget != nil {
		input.Rules.BudgetMinutes = login.OwnBudget
	}

	// What was used depends on the budget day, which only Evaluate can name. So ask once to learn
	// the day, then again with what the day has used.
	status, err := rules.Evaluate(input)
	if err != nil {
		return rules.Input{}, rules.Status{}, fmt.Errorf("child %q: %w", child.Name, err)
	}
	if input.UsedMinutes, err = tx.UsedMinutes(login, status.BudgetDay); err != nil {
		return rules.Input{}, rules.Status{}, err
	}
	if login.OwnBudget == nil { // extra minutes top up the shared budget only
		if input.ExtraMinutes, err = tx.ExtraMinutes(child.ID, status.BudgetDay); err != nil {
			return rules.Input{}, rules.Status{}, err
		}
	}
	if input.Grant, err = tx.ActiveGrant(child.ID, now); err != nil {
		return rules.Input{}, rules.Status{}, err
	}
	if status, err = rules.Evaluate(input); err != nil {
		return rules.Input{}, rules.Status{}, fmt.Errorf("child %q: %w", child.Name, err)
	}
	return input, status, nil
}

// uint32Converter turns ints into the protocol's uint32 without wrapping: a value out of range
// is remembered in err, so a run of conversions is checked once at the end.
type uint32Converter struct{ err error }

func (c *uint32Converter) of(n int) uint32 {
	if n < 0 || uint64(n) > math.MaxUint32 {
		c.err = errors.Join(c.err, fmt.Errorf("%d does not fit in uint32", n))
		return 0
	}
	return uint32(n)
}

func windowsToProto(u32 *uint32Converter, windows []rules.Window) []*screentimev1.TimeWindow {
	var result []*screentimev1.TimeWindow
	for _, w := range windows {
		result = append(result, &screentimev1.TimeWindow{StartMinute: u32.of(w.Start), EndMinute: u32.of(w.End)})
	}
	return result
}
