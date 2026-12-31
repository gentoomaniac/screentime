package server

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

const (
	protoTest  = screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST
	protoArmed = screentimev1.EnforcementMode_ENFORCEMENT_MODE_ARMED
)

func (e *env) setArmed(computer string, armed bool) {
	e.t.Helper()
	id := e.computer(computer).ID
	e.inTx(func(tx *store.Tx) error { return tx.SetArmed(id, armed) })
}

func (e *env) pollEvents(computer string, applied screentimev1.EnforcementMode, events ...*screentimev1.ActionEvent) *screentimev1.PollResponse {
	e.t.Helper()
	response, err := e.callRequest(computer, &screentimev1.PollRequest{AppliedMode: applied, Events: events})
	if err != nil {
		e.t.Fatalf("Poll(%s): %v", computer, err)
	}
	return response
}

func (e *env) events(computer string) []store.ComputerEvent {
	e.t.Helper()
	var events []store.ComputerEvent
	id := e.computer(computer).ID
	e.inTx(func(tx *store.Tx) error {
		var err error
		events, err = tx.EventsSince(id, time.Unix(0, 0))
		return err
	})
	return events
}

func lockEvent(seq uint64, at time.Time) *screentimev1.ActionEvent {
	return &screentimev1.ActionEvent{Seq: seq, Time: timestamppb.New(at), Uid: 1000, Kind: screentimev1.ActionKind_ACTION_KIND_LOCK, Simulated: true, Text: "time used up"}
}

func TestPollAnswersTheModeTheParentsChose(t *testing.T) {
	e := newEnv(t)
	if got := e.pollEvents("desktop", protoTest).Mode; got != protoTest {
		t.Errorf("mode of a new computer %v, want test", got)
	}

	e.setArmed("desktop", true)
	if got := e.pollEvents("desktop", protoTest).Mode; got != protoArmed {
		t.Errorf("mode after arming %v, want armed", got)
	}
	if got := e.pollEvents("laptop", protoTest).Mode; got != protoTest {
		t.Errorf("mode of the other computer %v, want it left in test mode", got)
	}
}

func TestPollStoresTheModeTheClientApplies(t *testing.T) {
	for name, tc := range map[string]struct {
		sent screentimev1.EnforcementMode
		want store.AppliedMode
	}{
		"test":      {protoTest, store.AppliedTest},
		"armed":     {protoArmed, store.AppliedArmed},
		"older one": {screentimev1.EnforcementMode_ENFORCEMENT_MODE_UNSPECIFIED, store.AppliedUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.setArmed("desktop", true) // so that what it applies is not what was asked for
			e.pollEvents("desktop", tc.sent)

			if got := e.computer("desktop"); got.Applied != tc.want || !got.Armed {
				t.Errorf("armed %v, applied %q; want armed, applied %q", got.Armed, got.Applied, tc.want)
			}
		})
	}
}

func TestPollForgetsAnOldClientsModeWhenItStopsReportingOne(t *testing.T) {
	e := newEnv(t)
	e.pollEvents("desktop", protoArmed)
	e.pollEvents("desktop", screentimev1.EnforcementMode_ENFORCEMENT_MODE_UNSPECIFIED)

	if got := e.computer("desktop").Applied; got != store.AppliedUnknown {
		t.Errorf("applied %q after a poll that names none, want none", got)
	}
}

func TestPollStoresEventsOnceAndAcknowledgesTheHighestSeq(t *testing.T) {
	e := newEnv(t)
	first := lockEvent(1, e.now.Add(-time.Minute))
	second := &screentimev1.ActionEvent{Seq: 2, Time: timestamppb.New(e.now), Uid: 1000, Kind: screentimev1.ActionKind_ACTION_KIND_NOTIFY, Text: "10 minutes left"}

	if got := e.pollEvents("desktop", protoTest, first, second).AckedEventSeq; got != 2 {
		t.Errorf("acknowledged %d, want 2", got)
	}
	// The same events again, as when the answer was lost, and one more.
	third := lockEvent(3, e.now)
	if got := e.pollEvents("desktop", protoTest, first, second, third).AckedEventSeq; got != 3 {
		t.Errorf("acknowledged %d, want 3", got)
	}
	// Another computer has numbers of its own.
	if got := e.pollEvents("laptop", protoTest).AckedEventSeq; got != 0 {
		t.Errorf("laptop acknowledged %d, want 0", got)
	}

	want := []store.ComputerEvent{
		{Seq: 3, At: e.now, UID: 1000, Kind: store.ActionLock, Simulated: true, Text: "time used up"},
		{Seq: 2, At: e.now, UID: 1000, Kind: store.ActionNotify, Text: "10 minutes left"},
		{Seq: 1, At: e.now.Add(-time.Minute), UID: 1000, Kind: store.ActionLock, Simulated: true, Text: "time used up"},
	}
	if diff := cmp.Diff(want, e.events("desktop")); diff != "" {
		t.Errorf("events differ (-want +got):\n%s", diff)
	}
}

func TestPollDoesNotBelieveWhatAClientClaimsAboutItsEvents(t *testing.T) {
	e := newEnv(t)
	tooLong := "a" + strings.Repeat("é", 150)
	response := e.pollEvents("desktop", protoTest,
		&screentimev1.ActionEvent{Seq: 1, Time: timestamppb.New(e.now), Kind: screentimev1.ActionKind_ACTION_KIND_NOTIFY, Text: "Evil\x00\n<b>text"},
		&screentimev1.ActionEvent{Seq: 2, Time: timestamppb.New(e.now.Add(time.Hour)), Kind: screentimev1.ActionKind_ACTION_KIND_NOTIFY, Text: tooLong},
		&screentimev1.ActionEvent{Seq: 3, Kind: screentimev1.ActionKind_ACTION_KIND_LOCK},
		&screentimev1.ActionEvent{Seq: 0, Time: timestamppb.New(e.now), Kind: screentimev1.ActionKind_ACTION_KIND_LOCK},
		&screentimev1.ActionEvent{Seq: 4, Time: timestamppb.New(e.now), Kind: screentimev1.ActionKind_ACTION_KIND_UNSPECIFIED},
		&screentimev1.ActionEvent{Seq: 5, Time: timestamppb.New(e.now), Kind: screentimev1.ActionKind(99)},
		&screentimev1.ActionEvent{Seq: math.MaxInt64 + 1, Time: timestamppb.New(e.now), Kind: screentimev1.ActionKind_ACTION_KIND_LOCK},
	)

	if response.AckedEventSeq != 3 {
		t.Errorf("acknowledged %d, want 3: the last event that made sense", response.AckedEventSeq)
	}
	got := e.events("desktop")
	if len(got) != 3 {
		t.Fatalf("%d events stored, want 3: %+v", len(got), got)
	}
	bySeq := map[int64]store.ComputerEvent{}
	for _, event := range got {
		bySeq[event.Seq] = event
	}
	if text := bySeq[1].Text; text != "Evil<b>text" {
		t.Errorf("text %q, want it stripped of what can't be shown", text)
	}
	if text := bySeq[2].Text; len(text) != 199 || !strings.HasPrefix(text, "a") {
		t.Errorf("text of %d bytes, want it cut before a character that would not fit (199)", len(text))
	}
	if at := bySeq[2].At; !at.Equal(e.now) {
		t.Errorf("an event from the future is at %v, want now (%v)", at, e.now)
	}
	if at := bySeq[3].At; !at.Equal(e.now) {
		t.Errorf("an event without a time is at %v, want now (%v)", at, e.now)
	}
}

func TestPollTakesNoMoreEventsThanAClientKeeps(t *testing.T) {
	e := newEnv(t)
	var events []*screentimev1.ActionEvent
	for seq := uint64(1); seq <= maxEventsPerPoll+5; seq++ {
		events = append(events, lockEvent(seq, e.now))
	}

	if got := e.pollEvents("desktop", protoTest, events...).AckedEventSeq; got != maxEventsPerPoll {
		t.Errorf("acknowledged %d, want %d", got, maxEventsPerPoll)
	}
}

func TestPruneHistoryDeletesEventsAfterThirtyDays(t *testing.T) {
	e := newEnv(t)
	e.pollEvents("desktop", protoTest,
		lockEvent(1, e.now.Add(-30*24*time.Hour-time.Second)),
		lockEvent(2, e.now.Add(-30*24*time.Hour)),
	)

	if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
		t.Fatal(err)
	}

	var seqs []int64
	for _, event := range e.events("desktop") {
		seqs = append(seqs, event.Seq)
	}
	if diff := cmp.Diff([]int64{2}, seqs); diff != "" {
		t.Errorf("seqs kept (-want +got):\n%s", diff)
	}
}
