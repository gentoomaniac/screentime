// Package store keeps the server's data in SQLite (design/server.md): children and their rules,
// computers, logins, reported usage, extra minutes, grants, time requests and pending commands.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// ErrNotFound is returned when a row asked for by name or token does not exist.
var ErrNotFound = errors.New("not found")

// migrations are applied in order; the number of applied ones is kept in PRAGMA user_version.
// Never edit one that has shipped: add a new one.
var migrations = []string{`
	CREATE TABLE children (
		id              INTEGER PRIMARY KEY,
		name            TEXT NOT NULL UNIQUE,
		reset_minute    INTEGER NOT NULL,
		budget_minutes  TEXT NOT NULL, -- JSON, 7 entries
		allowed         TEXT NOT NULL, -- JSON, 7 lists of windows
		denied          TEXT NOT NULL, -- JSON, 7 lists of windows
		warning_minutes TEXT NOT NULL, -- JSON
		grace_minutes   INTEGER NOT NULL
	);
	CREATE TABLE computers (
		id         INTEGER PRIMARY KEY,
		name       TEXT NOT NULL UNIQUE,
		token_hash BLOB NOT NULL UNIQUE
	);
	CREATE TABLE logins (
		id          INTEGER PRIMARY KEY,
		child_id    INTEGER NOT NULL REFERENCES children(id),
		computer_id INTEGER NOT NULL REFERENCES computers(id),
		uid         INTEGER NOT NULL,
		own_budget  TEXT, -- JSON, 7 entries; NULL means the login uses the child's shared budget
		is_admin    INTEGER NOT NULL DEFAULT 0,
		last_seen   INTEGER, -- unix seconds
		UNIQUE (computer_id, uid)
	);
	CREATE TABLE usage (
		login_id   INTEGER NOT NULL REFERENCES logins(id),
		budget_day TEXT NOT NULL,
		minutes    INTEGER NOT NULL,
		PRIMARY KEY (login_id, budget_day)
	);
	CREATE TABLE extra_minutes (
		child_id   INTEGER NOT NULL REFERENCES children(id),
		budget_day TEXT NOT NULL,
		minutes    INTEGER NOT NULL,
		PRIMARY KEY (child_id, budget_day)
	);
	CREATE TABLE commands (
		id       INTEGER PRIMARY KEY,
		login_id INTEGER NOT NULL REFERENCES logins(id),
		command  INTEGER NOT NULL
	);
`, `
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
`, `
	CREATE TABLE grants (
		child_id INTEGER PRIMARY KEY REFERENCES children(id), -- one grant per child
		until    INTEGER NOT NULL, -- unix seconds
		counts   INTEGER NOT NULL
	);
`, `
	ALTER TABLE children ADD COLUMN logout_after_grace INTEGER NOT NULL DEFAULT 0;
`, `
	ALTER TABLE usage ADD COLUMN overtime_minutes INTEGER NOT NULL DEFAULT 0; -- part of minutes used while not allowed
`, `
	CREATE TABLE requests (
		child_id        INTEGER NOT NULL REFERENCES children(id),
		id              TEXT NOT NULL, -- made by the client
		span_minutes    INTEGER NOT NULL, -- 0 means the rest of the budget day
		note            TEXT NOT NULL,
		made            INTEGER NOT NULL, -- unix milliseconds, at most the time it was first received
		state           TEXT NOT NULL, -- pending, approved or denied
		granted_minutes INTEGER NOT NULL,
		answered        INTEGER, -- unix milliseconds; NULL while pending
		PRIMARY KEY (child_id, id)
	);
`, `
	CREATE TABLE hour_usage (
		login_id   INTEGER NOT NULL REFERENCES logins(id),
		budget_day TEXT NOT NULL,
		hour       INTEGER NOT NULL CHECK (hour BETWEEN 0 AND 23), -- wall-clock hour in the server time zone
		minutes    INTEGER NOT NULL,
		PRIMARY KEY (login_id, budget_day, hour)
	);
`, `
	CREATE TABLE grant_history (
		id         INTEGER PRIMARY KEY,
		child_id   INTEGER NOT NULL REFERENCES children(id),
		from_at    INTEGER NOT NULL, -- unix seconds
		until      INTEGER NOT NULL, -- unix seconds
		counts     INTEGER NOT NULL,
		request_id TEXT NOT NULL, -- the request it approved; empty if the parent made it
		ended      INTEGER -- unix seconds; set when the parent ended it before until
	);
	CREATE INDEX grant_history_child ON grant_history (child_id, from_at);
`, `
	ALTER TABLE children ADD COLUMN statistics INTEGER NOT NULL DEFAULT 1; -- 0 keeps no history beyond what enforcement needs
`, `
	CREATE TABLE push_subscriptions (
		id       INTEGER PRIMARY KEY,
		endpoint TEXT NOT NULL UNIQUE,
		p256dh   TEXT NOT NULL,
		auth     TEXT NOT NULL,
		name     TEXT NOT NULL,
		added    INTEGER NOT NULL, -- unix seconds
		kinds    TEXT NOT NULL -- comma-separated kinds of notification this device gets
	);
`, `
	ALTER TABLE computers ADD COLUMN hostname       TEXT    NOT NULL DEFAULT ''; -- what the client reported about the computer
	ALTER TABLE computers ADD COLUMN os_name        TEXT    NOT NULL DEFAULT '';
	ALTER TABLE computers ADD COLUMN kernel         TEXT    NOT NULL DEFAULT '';
	ALTER TABLE computers ADD COLUMN architecture   TEXT    NOT NULL DEFAULT '';
	ALTER TABLE computers ADD COLUMN cpu_model      TEXT    NOT NULL DEFAULT '';
	ALTER TABLE computers ADD COLUMN cpu_cores      INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE computers ADD COLUMN memory_bytes   INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE computers ADD COLUMN boot_time      INTEGER NOT NULL DEFAULT 0; -- unix seconds; 0 if unknown
	ALTER TABLE computers ADD COLUMN client_version TEXT    NOT NULL DEFAULT ''; -- empty until a client that reports system information polls
	ALTER TABLE computers ADD COLUMN last_poll      INTEGER; -- unix seconds; NULL until the first poll
`, `
	ALTER TABLE computers ADD COLUMN armed        INTEGER NOT NULL DEFAULT 1; -- 0 is test mode; the computers that exist stay armed
	ALTER TABLE computers ADD COLUMN applied_mode TEXT    NOT NULL DEFAULT ''; -- what the client said in its last poll: 'test', 'armed' or '' (older client)
	CREATE TABLE computer_events (
		computer_id INTEGER NOT NULL REFERENCES computers(id),
		seq         INTEGER NOT NULL, -- the client's number; repeats are told apart by it
		at          INTEGER NOT NULL, -- unix seconds
		uid         INTEGER NOT NULL,
		kind        TEXT    NOT NULL,
		simulated   INTEGER NOT NULL,
		text        TEXT    NOT NULL,
		PRIMARY KEY (computer_id, seq)
	);
	CREATE INDEX computer_events_at ON computer_events (at);
`}

// Store is the database. It uses one connection, so transactions never run in parallel and an
// in-memory database stays the same database.
type Store struct {
	db *sql.DB
}

// Open opens the SQLite database at path (":memory:" for a private in-memory one) and brings its
// schema up to date.
func Open(path string) (*Store, error) {
	// Built as a URL so a path containing "?" or "#" stays a path.
	dsn := url.URL{
		Scheme:   "file",
		Opaque:   (&url.URL{Path: path}).EscapedPath(),
		RawQuery: url.Values{"_pragma": {"foreign_keys(1)", "busy_timeout(5000)"}}.Encode(),
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	var applied int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&applied); err != nil {
		return err
	}
	if applied > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this program knows (%d)", applied, len(migrations))
	}
	for version := applied + 1; version <= len(migrations); version++ {
		err := s.InTx(ctx, func(tx *Tx) error {
			if _, err := tx.tx.ExecContext(ctx, migrations[version-1]); err != nil {
				return err
			}
			// PRAGMA takes no parameters; version is our own counter.
			_, err := tx.tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version))
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", version, err)
		}
	}
	return nil
}

// Tx is a transaction; use it inside Store.InTx.
type Tx struct {
	ctx context.Context
	tx  *sql.Tx
}

// InTx runs fn in a transaction: committed when fn returns nil, rolled back otherwise.
func (s *Store) InTx(ctx context.Context, fn func(*Tx) error) error {
	sqlTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(&Tx{ctx: ctx, tx: sqlTx}); err != nil {
		_ = sqlTx.Rollback()
		return err
	}
	return sqlTx.Commit()
}
