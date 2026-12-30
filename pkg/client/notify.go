package client

import (
	"context"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	notificationsName  = "org.freedesktop.Notifications"
	notificationsPath  = "/org/freedesktop/Notifications"
	urgencyCritical    = byte(2)
	urgencyNormal      = byte(1)
	expireByServerHint = int32(-1)

	// askAction is the key of the "Ask for more time" action; the notification server hands it
	// back in ActionInvoked.
	askAction      = "ask"
	askActionLabel = "Ask for more time"
	// askActionWait is how long the notify helper waits for a click, and askActionSpan what the
	// click asks for.
	askActionWait = 60 * time.Second
	askActionSpan = "30"
)

// notificationBus is the part of the session bus connection the notification needs; *dbus.Conn
// is one, and tests replace it.
type notificationBus interface {
	Object(dest string, path dbus.ObjectPath) dbus.BusObject
	AddMatchSignal(options ...dbus.MatchOption) error
	Signal(ch chan<- *dbus.Signal)
}

// Notify shows a desktop notification on the session bus named by DBUS_SESSION_BUS_ADDRESS. It
// runs as the user, through the `notify` subcommand. With AskForTime it then waits for up to
// askActionWait for a click on the action, and asks for 30 minutes through socket, as the user.
func Notify(ctx context.Context, notice Notice, socket string) error {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("connect to session bus: %w", err)
	}
	defer conn.Close()
	ask := func(ctx context.Context) error { return AskRequest(ctx, socket, askActionSpan, "") }
	return notifyOn(ctx, conn, notice, ask, askActionWait)
}

func notifyOn(ctx context.Context, bus notificationBus, notice Notice, ask func(context.Context) error, wait time.Duration) error {
	// Listen before showing the notification, so a click can't come unseen.
	var signals chan *dbus.Signal
	if notice.AskForTime {
		signals = make(chan *dbus.Signal, 16)
		bus.Signal(signals)
		if err := bus.AddMatchSignal(dbus.WithMatchInterface(notificationsName), dbus.WithMatchObjectPath(notificationsPath)); err != nil {
			return fmt.Errorf("listen for the action: %w", err)
		}
	}

	urgency := urgencyNormal
	if notice.Critical {
		urgency = urgencyCritical
	}
	actions := []string{}
	if notice.AskForTime {
		actions = []string{askAction, askActionLabel}
	}
	call := bus.Object(notificationsName, notificationsPath).CallWithContext(ctx, notificationsName+".Notify", 0,
		"screentime", uint32(0), "", notice.Title, notice.Body, actions,
		map[string]dbus.Variant{"urgency": dbus.MakeVariant(urgency)}, expireByServerHint)
	if call.Err != nil {
		return fmt.Errorf("show notification: %w", call.Err)
	}
	if !notice.AskForTime {
		return nil
	}
	var id uint32
	if err := call.Store(&id); err != nil {
		return fmt.Errorf("notification id: %w", err)
	}

	timeout := time.After(wait)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout:
			return nil
		case signal := <-signals:
			switch actionOf(signal, id) {
			case askAction:
				return ask(ctx)
			case closedAction:
				return nil
			}
		}
	}
}

// closedAction stands for the notification being dismissed, which ends the wait.
const closedAction = "\x00closed"

// actionOf is the key of the action invoked on notification id by signal, closedAction if the
// notification was closed, and "" for any other signal.
func actionOf(signal *dbus.Signal, id uint32) string {
	if len(signal.Body) == 0 || signal.Body[0] != id {
		return ""
	}
	switch signal.Name {
	case notificationsName + ".ActionInvoked":
		if len(signal.Body) == 2 {
			if key, ok := signal.Body[1].(string); ok {
				return key
			}
		}
	case notificationsName + ".NotificationClosed":
		return closedAction
	}
	return ""
}
