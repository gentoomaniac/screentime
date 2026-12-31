package store

import (
	"database/sql"
	"fmt"
	"time"
)

// ActionKind is what a computer's client did, or in test mode would have done.
type ActionKind string

const (
	ActionLock          ActionKind = "lock"
	ActionLogout        ActionKind = "logout"
	ActionNotify        ActionKind = "notify"
	ActionTerminal      ActionKind = "terminal"
	ActionLoginDenied   ActionKind = "login_denied"
	ActionEventsDropped ActionKind = "events_dropped"
)

// ComputerEvent is one entry of a computer's log of actions. The store keeps it as given:
// limiting what a client may send is up to the caller.
type ComputerEvent struct {
	// Seq is the client's number, unique per computer.
	Seq  int64
	At   time.Time
	UID  uint32
	Kind ActionKind
	// Simulated is true for what test mode only pretended to do.
	Simulated bool
	Text      string
}

// SetArmed puts the computer in armed mode, or back in test mode. The client takes it from its
// next poll.
func (tx *Tx) SetArmed(computerID int64, armed bool) error {
	result, err := tx.tx.ExecContext(tx.ctx, "UPDATE computers SET armed = ? WHERE id = ?", armed, computerID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("computer %d: %w", computerID, ErrNotFound)
	}
	return nil
}

// AddEvents stores the events a computer reported. One whose seq the computer already has is
// ignored: the client repeats events until it sees them acknowledged.
func (tx *Tx) AddEvents(computerID int64, events []ComputerEvent) error {
	for _, e := range events {
		_, err := tx.tx.ExecContext(tx.ctx, `
			INSERT OR IGNORE INTO computer_events (computer_id, seq, at, uid, kind, simulated, text)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			computerID, e.Seq, e.At.Unix(), e.UID, e.Kind, e.Simulated, e.Text)
		if err != nil {
			return err
		}
	}
	return nil
}

// LastEventSeq is the highest seq stored for the computer, 0 if there is none.
func (tx *Tx) LastEventSeq(computerID int64) (int64, error) {
	var seq sql.NullInt64
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT MAX(seq) FROM computer_events WHERE computer_id = ?", computerID).Scan(&seq)
	return seq.Int64, err
}

// EventsSince lists the computer's events at or after since, newest first.
func (tx *Tx) EventsSince(computerID int64, since time.Time) ([]ComputerEvent, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT seq, at, uid, kind, simulated, text FROM computer_events
		WHERE computer_id = ? AND at >= ? ORDER BY at DESC, seq DESC`, computerID, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []ComputerEvent
	for rows.Next() {
		var e ComputerEvent
		var at int64
		if err := rows.Scan(&e.Seq, &at, &e.UID, &e.Kind, &e.Simulated, &e.Text); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		events = append(events, e)
	}
	return events, rows.Err()
}

// PruneEvents deletes the events before cutoff.
func (tx *Tx) PruneEvents(cutoff time.Time) error {
	_, err := tx.tx.ExecContext(tx.ctx, "DELETE FROM computer_events WHERE at < ?", cutoff.Unix())
	return err
}
