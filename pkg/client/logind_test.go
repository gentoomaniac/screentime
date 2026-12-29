package client

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/google/go-cmp/cmp"
)

// sessionProps builds the property map as logind returns it, structs decoded to []any.
func sessionProps(uid uint32, class, seat, typ string, active, locked, remote bool) map[string]dbus.Variant {
	seatPath := dbus.ObjectPath("/")
	if seat != "" {
		seatPath = dbus.ObjectPath("/org/freedesktop/login1/seat/" + seat)
	}
	return map[string]dbus.Variant{
		"User":       dbus.MakeVariant([]any{uid, dbus.ObjectPath("/org/freedesktop/login1/user/_1")}),
		"Seat":       dbus.MakeVariant([]any{seat, seatPath}),
		"Class":      dbus.MakeVariant(class),
		"Type":       dbus.MakeVariant(typ),
		"TTY":        dbus.MakeVariant(""),
		"Active":     dbus.MakeVariant(active),
		"LockedHint": dbus.MakeVariant(locked),
		"Remote":     dbus.MakeVariant(remote),
		"Name":       dbus.MakeVariant("ignored"),
	}
}

// fakeBus fails the test on any session path it was not given.
type fakeBus struct {
	t       *testing.T
	listed  map[string]dbus.ObjectPath
	listErr error
	props   map[dbus.ObjectPath]map[string]dbus.Variant
	propErr map[dbus.ObjectPath]error
	// calls records the lock and terminate requests, as "lock <id>" and "terminate <id>".
	calls    []string
	actError error
}

func (f *fakeBus) LockSession(_ context.Context, id string) error {
	f.calls = append(f.calls, "lock "+id)
	return f.actError
}

func (f *fakeBus) TerminateSession(_ context.Context, id string) error {
	f.calls = append(f.calls, "terminate "+id)
	return f.actError
}

func (f *fakeBus) ListSessions(context.Context) (map[string]dbus.ObjectPath, error) {
	return f.listed, f.listErr
}

func (f *fakeBus) SessionProperties(_ context.Context, path dbus.ObjectPath) (map[string]dbus.Variant, error) {
	if err := f.propErr[path]; err != nil {
		return nil, err
	}
	props, ok := f.props[path]
	if !ok {
		f.t.Errorf("unscripted properties request for %s", path)
	}
	return props, nil
}

func TestLogindSessions(t *testing.T) {
	captureLogs(t)
	bus := &fakeBus{
		t: t,
		listed: map[string]dbus.ObjectPath{
			"1": "/s/1",
			"2": "/s/2",
			"3": "/s/3",
		},
		props: map[dbus.ObjectPath]map[string]dbus.Variant{
			"/s/1": sessionProps(1000, "user", "seat0", "wayland", true, false, false),
			"/s/2": sessionProps(1001, "user", "", "tty", true, true, true),
		},
		propErr: map[dbus.ObjectPath]error{"/s/3": errors.New("gone")},
	}
	logind := &Logind{bus: bus}

	got, err := logind.Sessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	slices.SortFunc(got, func(a, b Session) int { return strings.Compare(a.ID, b.ID) })
	want := []Session{
		{ID: "1", UID: 1000, Class: "user", Seat: "seat0", Type: "wayland", Active: true},
		{ID: "2", UID: 1001, Class: "user", Type: "tty", Active: true, LockedHint: true, Remote: true},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sessions differ (-want +got):\n%s", diff)
	}
}

func TestLogindReadsTTY(t *testing.T) {
	captureLogs(t)
	props := sessionProps(1000, "user", "", "tty", true, false, true)
	props["TTY"] = dbus.MakeVariant("/dev/pts/3")
	logind := &Logind{bus: &fakeBus{
		t:      t,
		listed: map[string]dbus.ObjectPath{"1": "/s/1"},
		props:  map[dbus.ObjectPath]map[string]dbus.Variant{"/s/1": props},
	}}

	got, err := logind.Sessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TTY != "/dev/pts/3" {
		t.Errorf("sessions %+v, want one with TTY /dev/pts/3", got)
	}
}

func TestLogindLockAndTerminate(t *testing.T) {
	captureLogs(t)
	bus := &fakeBus{t: t}
	logind := &Logind{bus: bus}

	if err := logind.LockSession(t.Context(), "4"); err != nil {
		t.Error(err)
	}
	if err := logind.TerminateSession(t.Context(), "5"); err != nil {
		t.Error(err)
	}
	if diff := cmp.Diff([]string{"lock 4", "terminate 5"}, bus.calls); diff != "" {
		t.Errorf("calls differ (-want +got):\n%s", diff)
	}

	bus.actError = errors.New("no such session")
	if err := logind.LockSession(t.Context(), "6"); err == nil || !strings.Contains(err.Error(), "session 6") {
		t.Errorf("lock error %v, want one naming the session", err)
	}
	if err := logind.TerminateSession(t.Context(), "6"); err == nil || !strings.Contains(err.Error(), "session 6") {
		t.Errorf("terminate error %v, want one naming the session", err)
	}
}

func TestLogindSessionsListFails(t *testing.T) {
	captureLogs(t)
	logind := &Logind{bus: &fakeBus{t: t, listErr: errors.New("no bus")}}
	if _, err := logind.Sessions(t.Context()); err == nil {
		t.Error("want an error")
	}
}

func TestLogindSkipsSessionWithBadProperty(t *testing.T) {
	missing := sessionProps(1001, "user", "seat0", "x11", true, false, false)
	delete(missing, "LockedHint")
	wrongType := sessionProps(1002, "user", "seat0", "x11", true, false, false)
	wrongType["Active"] = dbus.MakeVariant("yes")
	captureLogs(t, "skipping session with unreadable properties", "skipping session with unreadable properties")
	logind := &Logind{bus: &fakeBus{
		t:      t,
		listed: map[string]dbus.ObjectPath{"1": "/s/1", "2": "/s/2", "3": "/s/3"},
		props: map[dbus.ObjectPath]map[string]dbus.Variant{
			"/s/1": sessionProps(1000, "user", "seat0", "x11", true, false, false),
			"/s/2": missing,
			"/s/3": wrongType,
		},
	}}

	got, err := logind.Sessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Session{{ID: "1", UID: 1000, Class: "user", Seat: "seat0", Type: "x11", Active: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sessions differ (-want +got):\n%s", diff)
	}
}

func TestLogindChangedCoalesces(t *testing.T) {
	captureLogs(t)
	logind := &Logind{changes: make(chan struct{}, 1)}
	logind.notifyChanged()
	logind.notifyChanged()

	<-logind.Changed()
	select {
	case <-logind.Changed():
		t.Error("second notice should have been merged into the first")
	default:
	}
}
