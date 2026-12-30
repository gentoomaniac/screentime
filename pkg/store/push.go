package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// PushKind is a kind of notification a device can choose to get (design/push.md).
type PushKind string

// PushKindRequests is a new time request.
const PushKindRequests PushKind = "requests"

// PushKinds are all the kinds. A new device gets all of them.
var PushKinds = []PushKind{PushKindRequests}

// ErrTooManyPushSubscriptions is returned when adding a device would pass the limit.
var ErrTooManyPushSubscriptions = errors.New("too many devices")

// PushSubscription is a browser's Web Push subscription: where to send, the keys to encrypt
// with, and what the device wants to be told about.
type PushSubscription struct {
	ID       int64
	Endpoint string
	P256dh   string
	Auth     string
	Name     string
	Added    time.Time
	Kinds    []PushKind
}

// Wants says whether the device gets notifications of the kind.
func (s PushSubscription) Wants(kind PushKind) bool { return slices.Contains(s.Kinds, kind) }

// AddPushSubscription stores a device, which gets all kinds. A device that is stored already,
// by its endpoint, only has its keys replaced: the browser renews them now and then, and the
// name and the kinds the parent chose stay. A new one is refused beyond limit devices.
func (tx *Tx) AddPushSubscription(sub PushSubscription, limit int) error {
	result, err := tx.tx.ExecContext(tx.ctx, "UPDATE push_subscriptions SET p256dh = ?, auth = ? WHERE endpoint = ?", sub.P256dh, sub.Auth, sub.Endpoint)
	if err != nil {
		return err
	}
	if renewed, err := result.RowsAffected(); err != nil || renewed > 0 {
		return err
	}
	var count int
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT COUNT(*) FROM push_subscriptions").Scan(&count); err != nil {
		return err
	}
	if count >= limit {
		return ErrTooManyPushSubscriptions
	}
	_, err = tx.tx.ExecContext(tx.ctx, `
		INSERT INTO push_subscriptions (endpoint, p256dh, auth, name, added, kinds) VALUES (?, ?, ?, ?, ?, ?)`,
		sub.Endpoint, sub.P256dh, sub.Auth, sub.Name, sub.Added.Unix(), joinKinds(PushKinds))
	return err
}

// PushSubscriptions returns the devices, the oldest first.
func (tx *Tx) PushSubscriptions() ([]PushSubscription, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, "SELECT id, endpoint, p256dh, auth, name, added, kinds FROM push_subscriptions ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var subs []PushSubscription
	for rows.Next() {
		var sub PushSubscription
		var added int64
		var kinds string
		if err := rows.Scan(&sub.ID, &sub.Endpoint, &sub.P256dh, &sub.Auth, &sub.Name, &added, &kinds); err != nil {
			return nil, err
		}
		sub.Added = time.Unix(added, 0)
		for kind := range strings.SplitSeq(kinds, ",") {
			if kind != "" {
				sub.Kinds = append(sub.Kinds, PushKind(kind))
			}
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

// UpdatePushSubscription renames a device and sets the kinds it gets.
func (tx *Tx) UpdatePushSubscription(id int64, name string, kinds []PushKind) error {
	for _, kind := range kinds {
		if !slices.Contains(PushKinds, kind) {
			return fmt.Errorf("unknown kind %q", kind)
		}
	}
	result, err := tx.tx.ExecContext(tx.ctx, "UPDATE push_subscriptions SET name = ?, kinds = ? WHERE id = ?", name, joinKinds(kinds), id)
	return expectOneRow(result, err)
}

// RemovePushSubscription removes a device.
func (tx *Tx) RemovePushSubscription(id int64) error {
	result, err := tx.tx.ExecContext(tx.ctx, "DELETE FROM push_subscriptions WHERE id = ?", id)
	return expectOneRow(result, err)
}

func joinKinds(kinds []PushKind) string {
	names := make([]string, len(kinds))
	for i, kind := range kinds {
		names[i] = string(kind)
	}
	return strings.Join(names, ",")
}

// expectOneRow turns a change that touched no row into ErrNotFound.
func expectOneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return ErrNotFound
	}
	return nil
}
