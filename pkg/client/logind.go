package client

import (
	"context"
	"fmt"

	"github.com/godbus/dbus/v5"
	"github.com/rs/zerolog/log"
)

const (
	logindName         = "org.freedesktop.login1"
	logindPath         = "/org/freedesktop/login1"
	logindManagerIface = "org.freedesktop.login1.Manager"
	logindSessionIface = "org.freedesktop.login1.Session"
	logindSessionPaths = "/org/freedesktop/login1/session"
)

// Session is what the client needs to know of one logind session.
type Session struct {
	ID    string
	UID   uint32
	Class string
	// Seat is empty for sessions without a seat, such as SSH.
	Seat string
	Type string
	// TTY is the terminal of a text console or an SSH session with a pty, as logind names it
	// (e.g. "/dev/pts/3" or "tty2"), or empty.
	TTY        string
	Active     bool
	LockedHint bool
	Remote     bool
}

// SessionSource lists the current sessions and tells when they may have changed.
type SessionSource interface {
	Sessions(ctx context.Context) ([]Session, error)
	// Changed receives a value after any change worth listing the sessions again for.
	Changed() <-chan struct{}
}

// logindBus is the part of the D-Bus API the adapter uses, so tests need no real bus.
type logindBus interface {
	// ListSessions returns the session ids with their object paths.
	ListSessions(ctx context.Context) (map[string]dbus.ObjectPath, error)
	SessionProperties(ctx context.Context, path dbus.ObjectPath) (map[string]dbus.Variant, error)
	LockSession(ctx context.Context, id string) error
	TerminateSession(ctx context.Context, id string) error
}

// Logind is the SessionSource backed by systemd-logind.
type Logind struct {
	bus     logindBus
	changes chan struct{}
}

// ConnectLogind connects to the system bus and follows logind's session signals.
func ConnectLogind() (*Logind, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("connect to system bus: %w", err)
	}
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchObjectPath(logindPath), dbus.WithMatchInterface(logindManagerIface), dbus.WithMatchMember("SessionNew")},
		{dbus.WithMatchObjectPath(logindPath), dbus.WithMatchInterface(logindManagerIface), dbus.WithMatchMember("SessionRemoved")},
		{dbus.WithMatchPathNamespace(logindSessionPaths), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")},
	} {
		if err := conn.AddMatchSignal(match...); err != nil {
			conn.Close()
			return nil, fmt.Errorf("subscribe to logind signals: %w", err)
		}
	}

	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	l := &Logind{bus: dbusLogind{conn}, changes: make(chan struct{}, 1)}
	go func() {
		// The channel is closed when the connection is.
		for range signals {
			l.notifyChanged()
		}
	}()
	return l, nil
}

func (l *Logind) notifyChanged() {
	select {
	case l.changes <- struct{}{}:
	default: // one pending notice is enough
	}
}

func (l *Logind) Changed() <-chan struct{} { return l.changes }

// Sessions lists all sessions, on any seat or none.
func (l *Logind) Sessions(ctx context.Context) ([]Session, error) {
	paths, err := l.bus.ListSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	sessions := make([]Session, 0, len(paths))
	for id, path := range paths {
		props, err := l.bus.SessionProperties(ctx, path)
		if err != nil {
			// The session usually ended between the listing and now.
			log.Debug().Err(err).Str("session", id).Msg("skipping session whose properties can't be read")
			continue
		}
		session, err := parseSession(id, props)
		if err != nil {
			// One odd session must not hide the others from the count.
			log.Warn().Err(err).Str("session", id).Msg("skipping session with unreadable properties")
			continue
		}
		sessions = append(sessions, session)
	}
	return sessions, nil
}

// LockSession asks the session's screen locker to lock.
func (l *Logind) LockSession(ctx context.Context, id string) error {
	if err := l.bus.LockSession(ctx, id); err != nil {
		return fmt.Errorf("lock session %s: %w", id, err)
	}
	return nil
}

// TerminateSession logs the session out by ending it.
func (l *Logind) TerminateSession(ctx context.Context, id string) error {
	if err := l.bus.TerminateSession(ctx, id); err != nil {
		return fmt.Errorf("terminate session %s: %w", id, err)
	}
	return nil
}

func parseSession(id string, props map[string]dbus.Variant) (Session, error) {
	session := Session{ID: id}
	var user struct {
		UID  uint32
		Path dbus.ObjectPath
	}
	var seat struct {
		Name string
		Path dbus.ObjectPath
	}
	for _, field := range []struct {
		name string
		into any
	}{
		{"User", &user},
		{"Seat", &seat},
		{"Class", &session.Class},
		{"Type", &session.Type},
		{"TTY", &session.TTY},
		{"Active", &session.Active},
		{"LockedHint", &session.LockedHint},
		{"Remote", &session.Remote},
	} {
		value, ok := props[field.name]
		if !ok {
			return Session{}, fmt.Errorf("session %s: no property %s", id, field.name)
		}
		if err := value.Store(field.into); err != nil {
			return Session{}, fmt.Errorf("session %s: property %s: %w", id, field.name, err)
		}
	}
	session.UID = user.UID
	session.Seat = seat.Name
	return session, nil
}

// dbusLogind is logindBus on a real connection.
type dbusLogind struct {
	conn *dbus.Conn
}

func (d dbusLogind) ListSessions(ctx context.Context) (map[string]dbus.ObjectPath, error) {
	var listed []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	call := d.conn.Object(logindName, logindPath).CallWithContext(ctx, logindManagerIface+".ListSessions", 0)
	if err := call.Store(&listed); err != nil {
		return nil, err
	}
	paths := make(map[string]dbus.ObjectPath, len(listed))
	for _, s := range listed {
		paths[s.ID] = s.Path
	}
	return paths, nil
}

func (d dbusLogind) SessionProperties(ctx context.Context, path dbus.ObjectPath) (map[string]dbus.Variant, error) {
	var props map[string]dbus.Variant
	call := d.conn.Object(logindName, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", 0, logindSessionIface)
	if err := call.Store(&props); err != nil {
		return nil, err
	}
	return props, nil
}

func (d dbusLogind) LockSession(ctx context.Context, id string) error {
	return d.conn.Object(logindName, logindPath).CallWithContext(ctx, logindManagerIface+".LockSession", 0, id).Err
}

func (d dbusLogind) TerminateSession(ctx context.Context, id string) error {
	return d.conn.Object(logindName, logindPath).CallWithContext(ctx, logindManagerIface+".TerminateSession", 0, id).Err
}
