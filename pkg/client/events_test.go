package client

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
)

var errBoom = errors.New("boom")

func seqsOf(events []Event) []uint64 {
	var seqs []uint64
	for _, e := range events {
		seqs = append(seqs, e.Seq)
	}
	return seqs
}

func TestEventsAreNumberedAndAcknowledged(t *testing.T) {
	state := newState()
	for range 3 {
		state.addEvent(Event{Kind: EventLock})
	}
	if diff := cmp.Diff([]uint64{1, 2, 3}, seqsOf(state.Events)); diff != "" {
		t.Errorf("seqs (-want +got):\n%s", diff)
	}

	state.ackEvents(2)
	if diff := cmp.Diff([]uint64{3}, seqsOf(state.Events)); diff != "" {
		t.Errorf("seqs after the ack (-want +got):\n%s", diff)
	}
	state.ackEvents(1) // an older ack changes nothing
	if state.LastEventSeq != 3 || len(state.Events) != 1 {
		t.Errorf("after an old ack: last seq %d with %d events, want 3 with 1", state.LastEventSeq, len(state.Events))
	}
}

func TestEventsContinueAfterTheServersSeqIfTheStateWasLost(t *testing.T) {
	state := newState()
	state.ackEvents(40) // the server has seen 40 of an earlier life of this client

	state.addEvent(Event{Kind: EventLock})

	if diff := cmp.Diff([]uint64{41}, seqsOf(state.Events)); diff != "" {
		t.Errorf("seqs (-want +got):\n%s", diff)
	}
}

func TestFullQueueDropsTheOldestBehindOneMarker(t *testing.T) {
	state := newState()
	for range maxQueuedEvents {
		state.addEvent(Event{Kind: EventLock})
	}
	state.addEvent(Event{Kind: EventNotify})

	first := state.Events[0]
	if first.Kind != EventEventsDropped || first.Dropped != droppedBatch || first.Seq != droppedBatch {
		t.Errorf("first event %+v, want a marker for %d events with the seq of the last of them", first, droppedBatch)
	}
	if got, want := len(state.Events), maxQueuedEvents-droppedBatch+2; got != want {
		t.Errorf("%d events, want %d", got, want)
	}

	// The next overflow takes the marker with it and counts what it stood for.
	for len(state.Events) < maxQueuedEvents {
		state.addEvent(Event{Kind: EventLock})
	}
	state.addEvent(Event{Kind: EventLock})
	if first := state.Events[0]; first.Kind != EventEventsDropped || first.Dropped != 2*droppedBatch-1 {
		// The marker of the first batch and 99 events of the second.
		t.Errorf("first event %+v, want one marker for %d events", first, 2*droppedBatch-1)
	}
	for i := 1; i < len(state.Events); i++ {
		if state.Events[i].Seq <= state.Events[i-1].Seq {
			t.Fatalf("seq %d after %d: the queue must stay in rising order", state.Events[i].Seq, state.Events[i-1].Seq)
		}
	}
}

func TestEventsSurviveARestart(t *testing.T) {
	captureLogs(t)
	state := newState()
	state.addEvent(Event{Time: noon, UID: 1000, Kind: EventLock, Simulated: true, Text: "time used up"})

	got := savedAndRead(t, state)

	if diff := cmp.Diff(state, got); diff != "" {
		t.Errorf("state differs (-want +got):\n%s", diff)
	}
}

func TestPollRepeatsEventsUntilTheyAreAcknowledged(t *testing.T) {
	p := newPollerTest(t, newState())
	p.counter.RecordEvent(1000, EventLock, true, "time used up")
	p.counter.RecordEvent(1000, EventNotify, true, "10 minutes of screen time left")
	lost := scriptedPoll{err: errBoom}
	unacked := answerOf(1000, loginState(day, 100))
	acked := answerOf(1000, loginState(day, 100))
	acked.response.AckedEventSeq = 1
	p.script(lost, unacked, acked, answerOf(1000, loginState(day, 100)))

	_ = p.poll() // lost: the events must go again
	p.mustPoll(t)
	p.mustPoll(t)
	p.counter.RecordEvent(1000, EventLogout, true, "grace period over")
	p.mustPoll(t)

	var got [][]uint64
	for _, request := range p.service.requests {
		var seqs []uint64
		for _, event := range request.Events {
			seqs = append(seqs, event.Seq)
		}
		got = append(got, seqs)
	}
	want := [][]uint64{{1, 2}, {1, 2}, {1, 2}, {2, 3}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events per poll (-want +got):\n%s", diff)
	}
}

func TestPollSendsTheEventsAsTheyAre(t *testing.T) {
	p := newPollerTest(t, newState())
	p.counter.RecordEvent(1000, EventLoginDenied, true, "time used up")
	p.script(answerOf(1000, loginState(day, 100)))

	p.mustPoll(t)

	want := []*screentimev1.ActionEvent{{
		Seq: 1, Time: timestamppb.New(noon), Uid: 1000, Kind: screentimev1.ActionKind_ACTION_KIND_LOGIN_DENIED, Simulated: true, Text: "time used up",
	}}
	if diff := cmp.Diff(want, p.service.requests[0].Events, protocmp.Transform()); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestPollSendsTheNumberOfDroppedEventsAsText(t *testing.T) {
	event := Event{Seq: 7, Time: noon, Kind: EventEventsDropped, Dropped: 100}

	if got := event.toProto().Text; got != "100" {
		t.Errorf("text %q, want the count", got)
	}
}

func TestEnforcerRecordsWhatItDoes(t *testing.T) {
	e := newEnforcerTest(t)
	e.setLeft(0)
	e.source.set(plasma, sshPty)

	e.tick()
	e.wantEvents(
		Event{UID: 1000, Kind: EventLock, Text: "time used up"},
		Event{UID: 1000, Kind: EventTerminal, Text: overNotice},
		Event{UID: 1000, Kind: EventNotify, Text: overNotice},
	)
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice, "tty /dev/pts/3: screentime: "+overNotice)

	e.source.set(locked(plasma), sshPty)
	e.elapse(10 * time.Minute)
	e.wantEvents(
		Event{UID: 1000, Kind: EventLogout, Text: "grace period over, time used up"},
		Event{UID: 1000, Kind: EventLogout, Text: "grace period over, time used up"},
	)
	e.wantCalls("terminate 1", "terminate 2")
}

func TestEnforcerRecordsEachSimulatedActionOnceInTestMode(t *testing.T) {
	e := testModeEnforcer(t)
	e.setLeft(0)
	e.source.set(plasma, sshPty)

	e.elapse(20 * time.Minute) // the sessions stay, so every tick would do it all again
	e.wantCalls()
	e.wantEvents(
		Event{UID: 1000, Kind: EventLock, Simulated: true, Text: "time used up"},
		Event{UID: 1000, Kind: EventTerminal, Simulated: true, Text: overNotice},
		Event{UID: 1000, Kind: EventNotify, Simulated: true, Text: overNotice},
		Event{UID: 1000, Kind: EventLogout, Simulated: true, Text: "grace period over, time used up"},
		Event{UID: 1000, Kind: EventLogout, Simulated: true, Text: "grace period over, time used up"},
	)
}

func TestEnforcerRecordsTheParentsCommands(t *testing.T) {
	for name, tc := range map[string]struct {
		testMode bool
		command  screentimev1.Command
		want     Event
	}{
		"lock":               {false, screentimev1.Command_COMMAND_LOCK_NOW, Event{UID: 1000, Kind: EventLock, Text: "Lock now from the parents"}},
		"log out":            {false, screentimev1.Command_COMMAND_LOG_OUT_NOW, Event{UID: 1000, Kind: EventLogout, Text: "Log out now from the parents"}},
		"lock in test mode":  {true, screentimev1.Command_COMMAND_LOCK_NOW, Event{UID: 1000, Kind: EventLock, Simulated: true, Text: "Lock now from the parents"}},
		"log out in testing": {true, screentimev1.Command_COMMAND_LOG_OUT_NOW, Event{UID: 1000, Kind: EventLogout, Simulated: true, Text: "Log out now from the parents"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnforcerTest(t)
			if tc.testMode {
				e.state.state.Mode = ModeTest
			}
			e.source.set(plasma)
			e.commands = []PendingCommand{{UID: 1000, Command: tc.command}}

			e.tick()
			e.wantEvents(tc.want)
			if !tc.testMode {
				e.wantCalls(map[screentimev1.Command]string{screentimev1.Command_COMMAND_LOCK_NOW: "lock 1", screentimev1.Command_COMMAND_LOG_OUT_NOW: "terminate 1"}[tc.command])
			}
		})
	}
}

func TestEnforcerRecordsOnlyWhatSucceeded(t *testing.T) {
	e := newEnforcerTest(t, "desktop notification failed")
	e.actions.notifyErr = errBoom
	e.setLeft(0)
	e.source.set(plasma)

	e.tick()
	e.wantEvents(Event{UID: 1000, Kind: EventLock, Text: "time used up"})
	e.wantCalls("lock 1", "notify 1000 critical=true ask=false: "+overNotice)
}

// failingLocks fails the first lock, like a logind that is not ready yet.
type failingLocks struct {
	*fakeActions
	failures int
}

func (f *failingLocks) LockSession(ctx context.Context, id string) error {
	if f.failures > 0 {
		f.failures--
		return errBoom
	}
	return f.fakeActions.LockSession(ctx, id)
}

func TestEnforcerRecordsTheLockThatSucceedsAfterAFailedOne(t *testing.T) {
	e := newEnforcerTest(t, "locking session failed")
	e.enforcer.actions = &failingLocks{fakeActions: e.actions, failures: 1}
	e.setLeft(0)
	e.source.set(plasma)

	e.tick() // the lock fails: nothing done, nothing recorded
	e.wantEvents(Event{UID: 1000, Kind: EventNotify, Text: overNotice})
	e.wantCalls("notify 1000 critical=true ask=false: " + overNotice)
	e.tick()
	e.wantEvents(Event{UID: 1000, Kind: EventLock, Text: "time used up"})
	e.wantCalls("lock 1")
	e.tick() // later locks are not recorded again
	e.wantEvents()
	e.wantCalls("lock 1")
}

func TestEnforcerRecordsTheLogoutThatSucceedsAfterAFailedOne(t *testing.T) {
	e := newEnforcerTest(t, "logging out session failed")
	e.enforcer.actions = &failingLogouts{fakeActions: e.actions, failures: 1}
	e.setLeft(0)
	e.source.set(locked(plasma))
	e.tick()
	e.wantEvents(Event{UID: 1000, Kind: EventNotify, Text: overNotice})
	e.wantCalls("notify 1000 critical=true ask=false: " + overNotice)

	e.elapse(10 * time.Minute) // the attempt that ends the grace period fails
	e.wantEvents()
	e.wantCalls()
	e.tick()
	e.wantEvents(Event{UID: 1000, Kind: EventLogout, Text: "grace period over, time used up"})
	e.wantCalls("terminate 1")
}

type failingLogouts struct {
	*fakeActions
	failures int
}

func (f *failingLogouts) TerminateSession(ctx context.Context, id string) error {
	if f.failures > 0 {
		f.failures--
		return errBoom
	}
	return f.fakeActions.TerminateSession(ctx, id)
}

func TestEnforcerLogsEachSimulatedLogoutOnceInTestMode(t *testing.T) {
	e := testModeEnforcer(t)
	var logged bytes.Buffer
	log.Logger = zerolog.New(&logged) // captureLogs restores the logger when the test ends
	e.setLeft(0)
	e.source.set(plasma, sshPty)

	e.elapse(20 * time.Minute)
	e.skipCalls()
	e.state.events = nil

	if got := strings.Count(logged.String(), "test mode: would log out session"); got != 2 {
		t.Errorf("logged %d simulated log outs, want one per session (2)", got)
	}
}

func TestCheckServerRecordsRefusedLoginsOncePerMinute(t *testing.T) {
	captureLogs(t)
	path, source := startRequestServer(t, statusState(map[string]int64{day: usedUpSeconds}), time.Second, func(net.Conn) (uint32, error) { return 0, nil })

	for _, elapsed := range []time.Duration{0, 10 * time.Second, 61 * time.Second} {
		source.now = noon.Add(elapsed)
		if got := exchange(t, path, "check kid\n"); got != "deny budget_used_up" {
			t.Fatalf("answer %q", got)
		}
	}

	want := []Event{
		{Time: noon, UID: 1000, Kind: EventLoginDenied, Text: "time used up"},
		{Time: noon.Add(61 * time.Second), UID: 1000, Kind: EventLoginDenied, Text: "time used up"},
	}
	if diff := cmp.Diff(want, source.events, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestCheckServerRecordsASimulatedDenialInTestMode(t *testing.T) {
	captureLogs(t)
	state := statusState(map[string]int64{day: usedUpSeconds})
	state.Mode = ModeTest
	path, source := startRequestServer(t, state, time.Second, func(net.Conn) (uint32, error) { return 0, nil })

	if got := exchange(t, path, "check kid\n"); got != "allow" {
		t.Fatalf("answer %q, want allow", got)
	}

	want := []Event{{Time: noon, UID: 1000, Kind: EventLoginDenied, Simulated: true, Text: "time used up"}}
	if diff := cmp.Diff(want, source.events, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestCheckServerRecordsNothingForAnAllowedLogin(t *testing.T) {
	captureLogs(t)
	path, source := startRequestServer(t, statusState(map[string]int64{day: 630}), time.Second, func(net.Conn) (uint32, error) { return 0, nil })

	exchange(t, path, "check kid\n")

	if len(source.events) > 0 {
		t.Errorf("events %+v, want none", source.events)
	}
}
