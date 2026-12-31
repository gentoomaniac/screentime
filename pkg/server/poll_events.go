package server

import (
	"math"
	"time"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// maxEventsPerPoll is the most events one poll may carry: the client keeps no more than that.
const maxEventsPerPoll = 1000

// eventRetention is how long the log of actions is kept.
const eventRetention = 30 * 24 * time.Hour

var actionKindsFromProto = map[screentimev1.ActionKind]store.ActionKind{
	screentimev1.ActionKind_ACTION_KIND_LOCK:             store.ActionLock,
	screentimev1.ActionKind_ACTION_KIND_LOGOUT:           store.ActionLogout,
	screentimev1.ActionKind_ACTION_KIND_NOTIFY:           store.ActionNotify,
	screentimev1.ActionKind_ACTION_KIND_TERMINAL_MESSAGE: store.ActionTerminal,
	screentimev1.ActionKind_ACTION_KIND_LOGIN_DENIED:     store.ActionLoginDenied,
	screentimev1.ActionKind_ACTION_KIND_EVENTS_DROPPED:   store.ActionEventsDropped,
}

var appliedModesFromProto = map[screentimev1.EnforcementMode]store.AppliedMode{
	screentimev1.EnforcementMode_ENFORCEMENT_MODE_TEST:  store.AppliedTest,
	screentimev1.EnforcementMode_ENFORCEMENT_MODE_ARMED: store.AppliedArmed,
}

// eventsFromPoll turns what a client sent into what is stored, like systemInfoFromPoll: text is
// cleaned and cut, an event the server can't make sense of (no seq, an unknown kind) is dropped
// and a time that is missing or in the future is taken as now. A client never sends more than
// maxEventsPerPoll, so a longer list is cut.
func eventsFromPoll(sent []*screentimev1.ActionEvent, now time.Time) []store.ComputerEvent {
	var events []store.ComputerEvent
	for _, e := range sent[:min(len(sent), maxEventsPerPoll)] {
		kind, known := actionKindsFromProto[e.Kind]
		if e.Seq == 0 || e.Seq > math.MaxInt64 || !known {
			continue
		}
		at := now
		if e.Time != nil && !e.Time.AsTime().After(now) {
			at = e.Time.AsTime()
		}
		events = append(events, store.ComputerEvent{
			Seq: int64(e.Seq), At: at, UID: e.Uid, Kind: kind, Simulated: e.Simulated, Text: cleanText(e.Text),
		})
	}
	return events
}
