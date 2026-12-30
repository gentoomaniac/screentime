package client

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/google/go-cmp/cmp"
)

const testNotificationID = 42

// fakeNotificationBus is the session bus as the notification sees it: it records the Notify call, answers it
// with testNotificationID, and then delivers the signals the test scripted, as a click would.
// Calls to anything else fail the test (the embedded BusObject is nil).
type fakeNotificationBus struct {
	t         *testing.T
	notifyErr error
	scripted  []*dbus.Signal

	signals   chan<- *dbus.Signal
	listening bool
	notified  []any // the arguments of Notify
}

func (b *fakeNotificationBus) Object(dest string, path dbus.ObjectPath) dbus.BusObject {
	if dest != notificationsName || path != notificationsPath {
		b.t.Errorf("object %s %s, want the notification server", dest, path)
	}
	return fakeNotifications{bus: b}
}

func (b *fakeNotificationBus) AddMatchSignal(...dbus.MatchOption) error {
	b.listening = true
	return nil
}

func (b *fakeNotificationBus) Signal(ch chan<- *dbus.Signal) { b.signals = ch }

type fakeNotifications struct {
	dbus.BusObject
	bus *fakeNotificationBus
}

func (o fakeNotifications) CallWithContext(_ context.Context, method string, _ dbus.Flags, args ...any) *dbus.Call {
	if method != notificationsName+".Notify" {
		o.bus.t.Errorf("called %s, want Notify", method)
	}
	o.bus.notified = args
	for _, signal := range o.bus.scripted {
		o.bus.signals <- signal
	}
	return &dbus.Call{Err: o.bus.notifyErr, Body: []any{uint32(testNotificationID)}}
}

func actionInvoked(id uint32, key string) *dbus.Signal {
	return &dbus.Signal{Name: notificationsName + ".ActionInvoked", Body: []any{id, key}}
}

func notificationClosed(id uint32) *dbus.Signal {
	return &dbus.Signal{Name: notificationsName + ".NotificationClosed", Body: []any{id, uint32(1)}}
}

// asked counts the requests the action made.
type asked struct {
	times int
	err   error
}

func (a *asked) ask(context.Context) error {
	a.times++
	return a.err
}

func TestNotifyShowsAPlainNoticeWithoutWaiting(t *testing.T) {
	bus := &fakeNotificationBus{t: t}
	var request asked

	err := notifyOn(t.Context(), bus, Notice{Title: "Screen time", Body: "Screen time is over", Critical: true}, request.ask, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		"screentime", uint32(0), "", "Screen time", "Screen time is over",
		[]string{},
		map[string]dbus.Variant{"urgency": dbus.MakeVariant(urgencyCritical)},
		expireByServerHint,
	}
	if !reflect.DeepEqual(want, bus.notified) { // cmp can't look into dbus.Variant
		t.Errorf("Notify arguments %#v, want %#v", bus.notified, want)
	}
	if bus.listening || request.times != 0 {
		t.Errorf("listened for signals %v and asked %d times, want neither", bus.listening, request.times)
	}
}

func TestNotifyWithAnActionAsksForTimeWhenItIsClicked(t *testing.T) {
	bus := &fakeNotificationBus{t: t, scripted: []*dbus.Signal{
		actionInvoked(testNotificationID+1, askAction),                                  // another notification
		actionInvoked(testNotificationID, "something else"),                             // another action
		{Name: "org.example.Other", Body: []any{uint32(testNotificationID), askAction}}, // another signal
		actionInvoked(testNotificationID, askAction),
		actionInvoked(testNotificationID, askAction), // a second click is not waited for
	}}
	var request asked

	err := notifyOn(t.Context(), bus, Notice{Title: "Screen time", Body: "10 minutes of screen time left", AskForTime: true}, request.ask, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if request.times != 1 {
		t.Errorf("asked %d times, want once", request.times)
	}
	if !bus.listening {
		t.Error("did not listen for the action before showing the notice")
	}
	wantActions := []string{"ask", "Ask for more time"}
	if diff := cmp.Diff(wantActions, bus.notified[5]); diff != "" {
		t.Errorf("actions (-want +got):\n%s", diff)
	}
}

func TestNotifyWithAnActionReportsAFailedRequest(t *testing.T) {
	bus := &fakeNotificationBus{t: t, scripted: []*dbus.Signal{actionInvoked(testNotificationID, askAction)}}
	request := asked{err: errors.New("not managed")}

	err := notifyOn(t.Context(), bus, Notice{Body: "b", AskForTime: true}, request.ask, time.Hour)

	if !errors.Is(err, request.err) {
		t.Errorf("error %v, want the request's", err)
	}
}

func TestNotifyWithAnActionGivesUpWhenDismissedOrNotClicked(t *testing.T) {
	for name, tc := range map[string]struct {
		scripted []*dbus.Signal
		wait     time.Duration
	}{
		"dismissed": {[]*dbus.Signal{notificationClosed(testNotificationID)}, time.Hour},
		"clicks on other notifications, actions and signals don't count": {[]*dbus.Signal{
			actionInvoked(testNotificationID+1, askAction),
			actionInvoked(testNotificationID, "something else"),
			{Name: "org.example.Other", Body: []any{uint32(testNotificationID), askAction}},
			notificationClosed(testNotificationID),
		}, time.Hour},
		"not clicked": {nil, 20 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			bus := &fakeNotificationBus{t: t, scripted: tc.scripted}
			var request asked

			err := notifyOn(t.Context(), bus, Notice{Body: "b", AskForTime: true}, request.ask, tc.wait)

			if err != nil || request.times != 0 {
				t.Errorf("error %v, asked %d times; want nothing", err, request.times)
			}
		})
	}
}

func TestNotifyWithAnActionStopsWhenCancelled(t *testing.T) {
	bus := &fakeNotificationBus{t: t}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var request asked

	err := notifyOn(ctx, bus, Notice{Body: "b", AskForTime: true}, request.ask, time.Hour)

	if !errors.Is(err, context.Canceled) || request.times != 0 {
		t.Errorf("error %v, asked %d times; want cancelled and none", err, request.times)
	}
}

func TestNotifyFailsWhenTheServerRefuses(t *testing.T) {
	bus := &fakeNotificationBus{t: t, notifyErr: errors.New("no server")}
	var request asked

	err := notifyOn(t.Context(), bus, Notice{Body: "b", AskForTime: true}, request.ask, time.Hour)

	if err == nil || request.times != 0 {
		t.Errorf("error %v, asked %d times; want an error and none", err, request.times)
	}
}
