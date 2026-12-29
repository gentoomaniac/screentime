package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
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
	err := c.Store.InTx(ctx, func(tx *store.Tx) error {
		computer, err := tx.ComputerByToken(token)
		if errors.Is(err, store.ErrNotFound) {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("unknown token"))
		} else if err != nil {
			return err
		}
		logins, err := tx.LoginsOfComputer(computer.ID)
		if err != nil {
			return err
		}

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
	return connect.NewResponse(response), nil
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
	if status.GrantActive {
		state.GrantUntil = timestamppb.New(input.Grant.Until)
		state.GrantCounts = input.Grant.Counts
	}
	if u32.err != nil {
		return nil, fmt.Errorf("child %q: %w", child.Name, u32.err)
	}
	return state, nil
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
