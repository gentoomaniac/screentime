package server

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

func requestReport(uid uint32, id string, spanMinutes uint32, note string, made time.Time) *screentimev1.LoginReport {
	return &screentimev1.LoginReport{Uid: uid, BudgetDay: "2026-12-29", OpenRequest: &screentimev1.TimeRequest{
		Id: id, SpanMinutes: spanMinutes, Note: note, Made: timestamppb.New(made),
	}}
}

func answeringWith(id string, requestState screentimev1.RequestState, grantedMinutes uint32) func(*screentimev1.LoginState) {
	return func(s *screentimev1.LoginState) {
		s.RequestAnswer = &screentimev1.RequestAnswer{Id: id, State: requestState, GrantedMinutes: grantedMinutes}
	}
}

func TestPollTakesTheOpenRequestAndAnswersIt(t *testing.T) {
	const pending, approved = screentimev1.RequestState_REQUEST_STATE_PENDING, screentimev1.RequestState_REQUEST_STATE_APPROVED
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	e.link("laptop", 1000, nil)
	earlier := e.now.Add(-time.Minute)
	want := func(change func(*screentimev1.LoginState)) *screentimev1.PollResponse {
		return e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120, change)})
	}

	assertResponse(t, e.poll("desktop", requestReport(1000, "a", 60, "homework", earlier)), want(answeringWith("a", pending, 0)))

	// The other computer of the child sees the same request, and replaces it with a newer one.
	assertResponse(t, e.poll("laptop"), want(answeringWith("a", pending, 0)))
	assertResponse(t, e.poll("laptop", requestReport(1000, "b", 0, "", e.now.Add(-time.Second))), want(answeringWith("b", pending, 0)))

	// The desktop goes on reporting its replaced request, which changes nothing.
	assertResponse(t, e.poll("desktop", requestReport(1000, "a", 60, "homework", earlier)), want(answeringWith("b", pending, 0)))

	e.inTx(func(tx *store.Tx) error {
		ok, err := tx.AnswerRequest(e.anna.ID, "b", store.RequestApproved, 45, e.now)
		if !ok || err != nil {
			t.Fatalf("answer: %v, %v", ok, err)
		}
		return nil
	})
	for _, computer := range []string{"desktop", "laptop"} {
		assertResponse(t, e.poll(computer, requestReport(1000, "b", 0, "", e.now.Add(-time.Second))), want(answeringWith("b", approved, 45)))
	}

	// The answered request is not forgotten at once, and not kept forever.
	e.now = e.now.Add(24*time.Hour - time.Second)
	if got := e.poll("desktop").Logins[1000]; got.RequestAnswer == nil {
		t.Error("answered request gone within a day")
	}
	e.now = e.now.Add(time.Second)
	if got := e.poll("desktop").Logins[1000]; got.RequestAnswer != nil {
		t.Errorf("answered request %v still sent a day after", got.RequestAnswer)
	}
}

func TestPollRefusesAnInvalidRequest(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	made := e.now.Add(-time.Minute)

	for name, report := range map[string]*screentimev1.LoginReport{
		"no id":           requestReport(1000, "", 60, "", made),
		"id with a space": requestReport(1000, "a b", 60, "", made),
		"long id":         requestReport(1000, strings.Repeat("a", 65), 60, "", made),
		"odd span":        requestReport(1000, "a", 45, "", made),
		"long note":       requestReport(1000, "a", 60, strings.Repeat("x", 201), made),
		"newline":         requestReport(1000, "a", 60, "a\nb", made),
		"no made time":    {Uid: 1000, BudgetDay: "2026-12-29", OpenRequest: &screentimev1.TimeRequest{Id: "a", SpanMinutes: 60}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := e.call("desktop", report); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("code = %v (err %v), want %v", connect.CodeOf(err), err, connect.CodeInvalidArgument)
			}
		})
	}
	// None was stored.
	assertResponse(t, e.poll("desktop"), e.wantResponse(map[uint32]*screentimev1.LoginState{1000: state("2026-12-29", 120)}))
}

// protobuf refuses to carry invalid UTF-8 in either direction, so a poll can't show this one;
// the check stays for what the codec might let through.
func TestValidateRequestRefusesInvalidUTF8(t *testing.T) {
	request := &screentimev1.TimeRequest{Id: "a", SpanMinutes: 60, Note: "a\xffb", Made: timestamppb.Now()}
	if err := validateRequest(request); err == nil {
		t.Error("a note of invalid UTF-8 was accepted")
	}
	request.Note = "ä ö"
	if err := validateRequest(request); err != nil {
		t.Errorf("a valid note: %v", err)
	}
}
