package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/api/screentime/v1/screentimev1connect"
)

const token = "secret-token"

// stubClientService accepts calls with the right Bearer token and answers
// with a fixed response. It reports a test error on any call beyond the
// expected number.
type stubClientService struct {
	screentimev1connect.UnimplementedClientServiceHandler

	t             *testing.T
	expectedCalls int
	response      *screentimev1.PollResponse

	calls    int
	requests []*screentimev1.PollRequest
}

func (s *stubClientService) Poll(_ context.Context, req *connect.Request[screentimev1.PollRequest]) (*connect.Response[screentimev1.PollResponse], error) {
	s.calls++
	if s.calls > s.expectedCalls {
		s.t.Errorf("unexpected call %d to Poll, expected %d", s.calls, s.expectedCalls)
		return nil, connect.NewError(connect.CodeInternal, nil)
	}
	if req.Header().Get("Authorization") != "Bearer "+token {
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}
	s.requests = append(s.requests, req.Msg)
	return connect.NewResponse(s.response), nil
}

func newClient(t *testing.T, stub *stubClientService) screentimev1connect.ClientServiceClient {
	t.Helper()
	stub.t = t
	mux := http.NewServeMux()
	mux.Handle(screentimev1connect.NewClientServiceHandler(stub))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return screentimev1connect.NewClientServiceClient(server.Client(), server.URL)
}

func TestPoll(t *testing.T) {
	day := &screentimev1.DayWindows{
		Allowed: []*screentimev1.TimeWindow{{StartMinute: 900, EndMinute: 1020}},
		Denied:  []*screentimev1.TimeWindow{{StartMinute: 960, EndMinute: 990}},
	}
	stub := &stubClientService{
		expectedCalls: 1,
		response: &screentimev1.PollResponse{
			TimeZone:   "Europe/Berlin",
			ServerTime: timestamppb.New(time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)),
			Logins: map[uint32]*screentimev1.LoginState{
				1000: {
					ResetMinute:     240,
					BudgetMinutes:   []uint32{60, 60, 60, 60, 60, 90, 90},
					Windows:         []*screentimev1.DayWindows{day, day, day, day, day, day, day},
					BudgetDay:       "2026-12-29",
					MinutesLeft:     42,
					WarningMinutes:  []uint32{10, 2},
					GraceMinutes:    10,
					PendingCommands: []screentimev1.Command{screentimev1.Command_COMMAND_LOCK_NOW},
				},
			},
		},
	}
	client := newClient(t, stub)
	request := connect.NewRequest(&screentimev1.PollRequest{
		Logins: []*screentimev1.LoginReport{
			{Uid: 1000, BudgetDay: "2026-12-29", UsedMinutes: 18, OvertimeMinutes: 3, IsAdmin: true},
		},
	})
	request.Header().Set("Authorization", "Bearer "+token)

	response, err := client.Poll(context.Background(), request)
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}

	if len(stub.requests) != 1 || !proto.Equal(request.Msg, stub.requests[0]) {
		t.Errorf("stub saw requests %v, want [%v]", stub.requests, request.Msg)
	}
	if !proto.Equal(stub.response, response.Msg) {
		t.Errorf("client got %v, want %v", response.Msg, stub.response)
	}
}

func TestPollRefusesMissingOrWrongToken(t *testing.T) {
	for name, authorization := range map[string]string{
		"missing": "",
		"wrong":   "Bearer wrong",
	} {
		t.Run(name, func(t *testing.T) {
			stub := &stubClientService{expectedCalls: 1, response: &screentimev1.PollResponse{}}
			client := newClient(t, stub)
			request := connect.NewRequest(&screentimev1.PollRequest{})
			if authorization != "" {
				request.Header().Set("Authorization", authorization)
			}

			_, err := client.Poll(context.Background(), request)

			if code := connect.CodeOf(err); code != connect.CodeUnauthenticated {
				t.Errorf("Poll: code %v (err %v), want %v", code, err, connect.CodeUnauthenticated)
			}
			if len(stub.requests) != 0 {
				t.Errorf("stub handled a refused request: %v", stub.requests)
			}
		})
	}
}
