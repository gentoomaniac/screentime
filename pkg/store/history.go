package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Retention is how long the history (usage, hourly use, grants, requests) is kept.
type Retention string

const (
	Retention90Days  Retention = "90d"
	Retention1Year   Retention = "1y"
	Retention2Years  Retention = "2y"
	RetentionForever Retention = "forever"
)

// Retentions are the choices, shortest first.
var Retentions = []Retention{Retention90Days, Retention1Year, Retention2Years, RetentionForever}

// DefaultRetention is what applies until the parent chooses.
const DefaultRetention = Retention1Year

const retentionKey = "retention"

var retentionDays = map[Retention]int{Retention90Days: 90, Retention1Year: 365, Retention2Years: 730}

// Cutoff is the time before which history is deleted at now; ok is false for RetentionForever.
func (r Retention) Cutoff(now time.Time) (cutoff time.Time, ok bool) {
	days, ok := retentionDays[r]
	return now.AddDate(0, 0, -days), ok
}

// Retention returns the retention setting, DefaultRetention if none was chosen.
func (tx *Tx) Retention() (Retention, error) {
	var value string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT value FROM settings WHERE key = ?", retentionKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultRetention, nil
	}
	return Retention(value), err
}

// SetRetention stores the retention setting.
func (tx *Tx) SetRetention(retention Retention) error {
	if !slices.Contains(Retentions, retention) {
		return fmt.Errorf("unknown retention %q", retention)
	}
	_, err := tx.tx.ExecContext(tx.ctx, `
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, retentionKey, string(retention))
	return err
}

// PruneHistory deletes the child's history older than firstKeptDay (a budget day, "YYYY-MM-DD"):
// the usage, overtime and hourly use of its logins and its extra minutes before that day, and the
// grants that ended and the requests made before the time before. The caller makes sure that
// neither reaches into what enforcement needs: the current and previous budget day and a running
// grant. A request still in use stays whatever its age: the one Request returns while pending, and
// any answered within the last answeredRequestKept before now, which a client may yet be told of.
func (tx *Tx) PruneHistory(childID int64, firstKeptDay string, before, now time.Time) error {
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{"DELETE FROM usage WHERE budget_day < ? AND login_id IN (SELECT id FROM logins WHERE child_id = ?)", []any{firstKeptDay, childID}},
		{"DELETE FROM hour_usage WHERE budget_day < ? AND login_id IN (SELECT id FROM logins WHERE child_id = ?)", []any{firstKeptDay, childID}},
		{"DELETE FROM extra_minutes WHERE budget_day < ? AND child_id = ?", []any{firstKeptDay, childID}},
		{"DELETE FROM grant_history WHERE until < ? AND child_id = ?", []any{before.Unix(), childID}},
		{
			`DELETE FROM requests WHERE made < ? AND child_id = ?
			AND NOT (answered IS NOT NULL AND answered > ?)
			AND NOT (state = 'pending' AND id = (SELECT id FROM requests WHERE child_id = ? ORDER BY made DESC, rowid DESC LIMIT 1))`,
			[]any{before.UnixMilli(), childID, now.Add(-answeredRequestKept).UnixMilli(), childID},
		},
	} {
		if _, err := tx.tx.ExecContext(tx.ctx, statement.query, statement.args...); err != nil {
			return err
		}
	}
	return nil
}
