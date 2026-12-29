package client

import (
	"context"
	"fmt"

	"github.com/godbus/dbus/v5"
)

const (
	notificationsName  = "org.freedesktop.Notifications"
	notificationsPath  = "/org/freedesktop/Notifications"
	urgencyCritical    = byte(2)
	urgencyNormal      = byte(1)
	expireByServerHint = int32(-1)
)

// Notify shows a desktop notification on the session bus named by DBUS_SESSION_BUS_ADDRESS. It
// runs as the user, through the `notify` subcommand.
func Notify(ctx context.Context, title, body string, critical bool) error {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("connect to session bus: %w", err)
	}
	defer conn.Close()

	urgency := urgencyNormal
	if critical {
		urgency = urgencyCritical
	}
	call := conn.Object(notificationsName, notificationsPath).CallWithContext(ctx, notificationsName+".Notify", 0,
		"screentime", uint32(0), "", title, body, []string{},
		map[string]dbus.Variant{"urgency": dbus.MakeVariant(urgency)}, expireByServerHint)
	if call.Err != nil {
		return fmt.Errorf("show notification: %w", call.Err)
	}
	return nil
}
