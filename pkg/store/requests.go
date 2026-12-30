package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/rs/zerolog/log"
)

// RequestState is how far a child's request for more time has come.
type RequestState string

const (
	RequestPending  RequestState = "pending"
	RequestApproved RequestState = "approved"
	RequestDenied   RequestState = "denied"
)

// answeredRequestKept is how long an answered request is still handed back to the clients, so one
// that was offline can still tell its user. After that it is as good as gone.
const answeredRequestKept = 24 * time.Hour

// TimeRequest is a child's ask for more time (design/applet.md). The table keeps every request
// of a child by its id; the current one is the newest.
type TimeRequest struct {
	// ID is made by the client, so a repeated report of the same request changes nothing.
	ID string
	// SpanMinutes is what was asked for; 0 means the rest of the budget day.
	SpanMinutes int
	Note        string
	// Made is when the client made it, to the millisecond, but never later than the server first
	// heard of it.
	Made  time.Time
	State RequestState
	// GrantedMinutes is the span of the approving grant, 0 meaning the rest of the day.
	GrantedMinutes int
	// Answered is when the parent answered; zero while pending.
	Answered time.Time
}

// OfferRequest stores a request a client reported, unless the child's requests already have its
// id, whatever their state: a computer that keeps reporting a request another login has since
// replaced, or one that was answered, changes nothing. A time in the future is cut to now once, on
// first receipt, so a wrong clock can't keep later requests from being the newest. A request older
// than the retention is not stored: the daily prune would delete it, and a client that was
// offline for that long would bring it back. It reports whether the request is new, so was stored.
func (tx *Tx) OfferRequest(childID int64, request TimeRequest, now time.Time) (stored bool, err error) {
	made := min(request.Made.UnixMilli(), now.UnixMilli())
	retention, err := tx.Retention()
	if err != nil {
		return false, err
	}
	if oldest, kept := retention.Cutoff(now); kept && made < oldest.UnixMilli() {
		log.Debug().Int64("child", childID).Str("request", request.ID).Msg("ignoring a request older than the kept ones")
		return false, nil
	}
	result, err := tx.tx.ExecContext(tx.ctx, `
		INSERT OR IGNORE INTO requests (child_id, id, span_minutes, note, made, state, granted_minutes, answered)
		VALUES (?, ?, ?, ?, ?, ?, 0, NULL)`,
		childID, request.ID, request.SpanMinutes, request.Note, made, RequestPending)
	if err != nil {
		return false, err
	}
	inserted, err := result.RowsAffected()
	return inserted > 0, err
}

// Request returns the child's current request, the newest one; found is false if there is none,
// or if it was answered more than a day ago.
func (tx *Tx) Request(childID int64, now time.Time) (request TimeRequest, found bool, err error) {
	var made int64
	var answered sql.NullInt64
	err = tx.tx.QueryRowContext(tx.ctx, `
		SELECT id, span_minutes, note, made, state, granted_minutes, answered FROM requests
		WHERE child_id = ? ORDER BY made DESC, rowid DESC LIMIT 1`, childID).
		Scan(&request.ID, &request.SpanMinutes, &request.Note, &made, &request.State, &request.GrantedMinutes, &answered)
	if errors.Is(err, sql.ErrNoRows) {
		return TimeRequest{}, false, nil
	}
	if err != nil {
		return TimeRequest{}, false, err
	}
	request.Made = time.UnixMilli(made)
	if answered.Valid {
		request.Answered = time.UnixMilli(answered.Int64)
		if request.Answered.Before(now.Add(-answeredRequestKept)) || request.Answered.Equal(now.Add(-answeredRequestKept)) {
			return TimeRequest{}, false, nil
		}
	}
	return request, true, nil
}

// Requests returns all of the child's requests, oldest first.
func (tx *Tx) Requests(childID int64) ([]TimeRequest, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT id, span_minutes, note, made, state, granted_minutes, answered FROM requests
		WHERE child_id = ? ORDER BY made, rowid`, childID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var requests []TimeRequest
	for rows.Next() {
		var request TimeRequest
		var made int64
		var answered sql.NullInt64
		if err := rows.Scan(&request.ID, &request.SpanMinutes, &request.Note, &made, &request.State, &request.GrantedMinutes, &answered); err != nil {
			return nil, err
		}
		request.Made = time.UnixMilli(made)
		if answered.Valid {
			request.Answered = time.UnixMilli(answered.Int64)
		}
		requests = append(requests, request)
	}
	return requests, rows.Err()
}

// AnswerRequest marks the child's current request, if it has the given id and is pending,
// approved or denied. It reports false otherwise, e.g. for a request that was replaced or
// answered already.
func (tx *Tx) AnswerRequest(childID int64, id string, state RequestState, grantedMinutes int, now time.Time) (bool, error) {
	result, err := tx.tx.ExecContext(tx.ctx, `
		UPDATE requests SET state = ?, granted_minutes = ?, answered = ?
		WHERE child_id = ? AND id = ? AND state = ?
		AND id = (SELECT id FROM requests WHERE child_id = ? ORDER BY made DESC, rowid DESC LIMIT 1)`,
		state, grantedMinutes, now.UnixMilli(), childID, id, RequestPending, childID)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}
