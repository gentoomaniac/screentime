// Package client holds the client's session watching, time counting and local state, see
// design/client.md.
package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

const stateVersion = 1

// UserRules is what the client knows of a user's rules, enough to find the budget day. The
// server's answer fills it; until then the zero value stands for a reset
// at 00:00 in the local time zone.
type UserRules struct {
	ResetMinute int `json:"reset_minute"`
	// TimeZone is an IANA name; empty means the local time zone.
	TimeZone string `json:"time_zone"`
}

// Location returns the rules' time zone, or the local one if none is set or it is unknown.
func (r UserRules) Location() *time.Location {
	if r.TimeZone == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(r.TimeZone)
	if err != nil {
		log.Error().Err(err).Str("time_zone", r.TimeZone).Msg("unknown time zone, using local")
		return time.Local
	}
	return loc
}

// UserState is what is kept per local user.
type UserState struct {
	Rules UserRules `json:"rules"`
	// UsedSeconds is the time counted per budget day ("YYYY-MM-DD"); only the current and the
	// previous budget day are kept.
	UsedSeconds map[string]int64 `json:"used_seconds"`
	// OvertimeSeconds is the part of UsedSeconds that came while the user was not allowed to be
	// used, kept for the same budget days. A state file without it reads as none.
	OvertimeSeconds map[string]int64 `json:"overtime_seconds,omitempty"`
	// HourSeconds is the part of UsedSeconds per wall-clock hour (0 to 23, in the rules' time
	// zone) of each budget day, kept for the same budget days. A state file without it reads as
	// none.
	HourSeconds map[string][24]int64 `json:"hour_seconds,omitempty"`
	// Answer is the server's last answer for this user. Nil means unmanaged: no limits, because
	// the server never named the user, or no longer does.
	Answer *Answer `json:"answer,omitempty"`
	// Request is the user's latest request for more time. It is replaced, never changed.
	Request *Request `json:"request,omitempty"`
}

// Mode is whether the client really locks and logs out, or only records what it would do.
type Mode string

const (
	// ModeTest does everything but the actions themselves, see design/client.md.
	ModeTest Mode = "test"
	// ModeArmed enforces the limits.
	ModeArmed Mode = "armed"
)

// State is everything the client keeps on disk, by uid.
type State struct {
	Version int                   `json:"version"`
	Users   map[uint32]*UserState `json:"users"`
	// Mode is what the server last said. Empty means it never has, and counts as test mode:
	// a fresh install enforces nothing until the parents arm it. ReadState gives a file from
	// before test mode the mode it was enforcing in.
	Mode Mode `json:"mode,omitempty"`
	// Events wait here until the server has stored them, oldest first.
	Events []Event `json:"events,omitempty"`
	// LastEventSeq is the seq of the newest event made; the next one is one more.
	LastEventSeq uint64 `json:"last_event_seq,omitempty"`
}

// Enforcing tells whether the client really locks, logs out, notifies and refuses logins.
func (s State) Enforcing() bool { return s.Mode == ModeArmed }

func newState() State {
	return State{Version: stateVersion, Users: map[uint32]*UserState{}}
}

// ErrCorrupt means the state file exists but can't be used.
var ErrCorrupt = errors.New("corrupt state file")

// ReadState reads the state file without changing anything. A missing file gives an empty
// state; one that can't be used gives an error wrapping ErrCorrupt.
func ReadState(path string) (State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return newState(), nil
	}
	if err != nil {
		return State{}, fmt.Errorf("read state: %w", err)
	}

	var state State
	err = json.Unmarshal(data, &state)
	if err == nil && state.Version != stateVersion {
		err = fmt.Errorf("unknown state version %d", state.Version)
	}
	if err != nil {
		return State{}, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	if state.Users == nil {
		state.Users = map[uint32]*UserState{}
	}
	for uid, user := range state.Users {
		if user == nil {
			delete(state.Users, uid)
		}
	}
	// An upgrade must not silently stop enforcement: a file with answers in it but no mode comes
	// from a client that enforced.
	hasAnswer := func(user *UserState) bool { return user.Answer != nil }
	if state.Mode == "" && slices.ContainsFunc(slices.Collect(maps.Values(state.Users)), hasAnswer) {
		state.Mode = ModeArmed
	}
	return state, nil
}

// LoadState is ReadState for the running client: a corrupt file is moved aside and gives an
// empty state, so a broken file never keeps the client from running.
func LoadState(path string, now time.Time) (State, error) {
	state, err := ReadState(path)
	if !errors.Is(err, ErrCorrupt) {
		return state, err
	}
	aside := fmt.Sprintf("%s.corrupt-%s", path, now.Format("20060102T150405"))
	if renameErr := os.Rename(path, aside); renameErr != nil {
		return State{}, fmt.Errorf("move corrupt state aside: %w", renameErr)
	}
	log.Error().Err(err).Str("moved_to", aside).Msg("corrupt state file, starting empty")
	return newState(), nil
}

// SaveState writes the state file atomically, so a crash leaves the old or the new file.
func SaveState(path string, state State) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}

	dir := filepath.Dir(path)
	if err := ownedDir(dir, 0o700); err != nil {
		return err
	}
	// CreateTemp makes the file 0600.
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-")
	if err != nil {
		return fmt.Errorf("create temp state: %w", err)
	}
	defer os.Remove(tmp.Name())

	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write temp state: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replace state: %w", err)
	}
	// The rename is only durable once the directory entry is.
	dirFile, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open state dir: %w", err)
	}
	defer dirFile.Close()
	if err := dirFile.Sync(); err != nil {
		return fmt.Errorf("sync state dir: %w", err)
	}
	return nil
}

// ownedDir creates a directory, or sets the mode of an existing one. A directory
// owned by someone else is refused: its owner could swap the files in it.
func ownedDir(dir string, mode os.FileMode) error {
	if err := os.MkdirAll(dir, mode); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("stat dir: %w", err)
	}
	if owner := info.Sys().(*syscall.Stat_t).Uid; int(owner) != os.Geteuid() {
		return fmt.Errorf("dir %s is owned by uid %d, not %d", dir, owner, os.Geteuid())
	}
	if err := os.Chmod(dir, mode); err != nil {
		return fmt.Errorf("set dir mode: %w", err)
	}
	return nil
}
