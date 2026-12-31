package client

import (
	"strconv"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
)

const (
	// maxQueuedEvents bounds the events kept for a server that can't be reached.
	maxQueuedEvents = 1000
	// droppedBatch is how many of the oldest events go at once when the queue is full, so the
	// "dropped" marker is made once per batch and not on every event.
	droppedBatch = maxQueuedEvents / 10
	// deniedEventInterval is the least time between two recorded denials of one user: a lock
	// screen asks on every password try.
	deniedEventInterval = time.Minute
)

// EventKind is what an Event is about.
type EventKind string

const (
	EventLock          EventKind = "lock"
	EventLogout        EventKind = "logout"
	EventNotify        EventKind = "notify"
	EventTerminal      EventKind = "terminal"
	EventLoginDenied   EventKind = "login_denied"
	EventEventsDropped EventKind = "events_dropped"
)

var eventKindsToProto = map[EventKind]screentimev1.ActionKind{
	EventLock:          screentimev1.ActionKind_ACTION_KIND_LOCK,
	EventLogout:        screentimev1.ActionKind_ACTION_KIND_LOGOUT,
	EventNotify:        screentimev1.ActionKind_ACTION_KIND_NOTIFY,
	EventTerminal:      screentimev1.ActionKind_ACTION_KIND_TERMINAL_MESSAGE,
	EventLoginDenied:   screentimev1.ActionKind_ACTION_KIND_LOGIN_DENIED,
	EventEventsDropped: screentimev1.ActionKind_ACTION_KIND_EVENTS_DROPPED,
}

// Event is something the client did, or in test mode would have done, queued in the state file
// until the server has acknowledged it.
type Event struct {
	// Seq counts up for as long as the state file lives, see State.LastEventSeq.
	Seq       uint64    `json:"seq"`
	Time      time.Time `json:"time"`
	UID       uint32    `json:"uid,omitempty"`
	Kind      EventKind `json:"kind"`
	Simulated bool      `json:"simulated,omitempty"`
	// Text is the reason or the message shown.
	Text string `json:"text,omitempty"`
	// Dropped is, for an EventEventsDropped, how many events it stands for.
	Dropped int `json:"dropped,omitempty"`
}

func (e Event) toProto() *screentimev1.ActionEvent {
	text := e.Text
	if e.Kind == EventEventsDropped {
		text = strconv.Itoa(e.Dropped)
	}
	return &screentimev1.ActionEvent{
		Seq:       e.Seq,
		Time:      timestamppb.New(e.Time),
		Uid:       e.UID,
		Kind:      eventKindsToProto[e.Kind],
		Simulated: e.Simulated,
		Text:      text,
	}
}

// addEvent numbers the event and queues it. A full queue first loses its oldest events, which one
// marker stands for, taking the seq of the last of them so that seqs stay unique and rising.
func (s *State) addEvent(event Event) {
	if len(s.Events) >= maxQueuedEvents {
		lost := s.Events[:droppedBatch]
		marker := Event{Seq: lost[len(lost)-1].Seq, Time: event.Time, Kind: EventEventsDropped}
		for _, e := range lost {
			if e.Kind == EventEventsDropped {
				marker.Dropped += e.Dropped
			} else {
				marker.Dropped++
			}
		}
		s.Events = append([]Event{marker}, s.Events[droppedBatch:]...)
	}
	s.LastEventSeq++
	event.Seq = s.LastEventSeq
	s.Events = append(s.Events, event)
}

// ackEvents forgets the events the server has stored, and never numbers a new one below its seq:
// a client whose state file was lost would otherwise have its events taken for repeats.
func (s *State) ackEvents(seq uint64) {
	var kept []Event
	for _, e := range s.Events {
		if e.Seq > seq {
			kept = append(kept, e)
		}
	}
	s.Events = kept
	s.LastEventSeq = max(s.LastEventSeq, seq)
}

// reasonText says why use is refused, short and for the parents.
func reasonText(reason rules.Reason) string {
	switch reason {
	case rules.ReasonBudgetUsedUp:
		return "time used up"
	case rules.ReasonDeniedWindow, rules.ReasonOutsideAllowedWindow:
		return "outside the allowed hours"
	default:
		return string(reason)
	}
}
