package client

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// lockedBuffer is a buffer that several goroutines may log to.
type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

// captureLogs routes the log into the test, which fails on any warning or error line that
// expectLogs did not name, and on any named one that never came.
func captureLogs(t *testing.T, expectLogs ...string) {
	t.Helper()
	var buf lockedBuffer
	previous := log.Logger
	log.Logger = zerolog.New(&buf).Level(zerolog.WarnLevel)
	t.Cleanup(func() {
		log.Logger = previous
		balance := map[string]int{}
		for _, message := range expectLogs {
			balance[message]--
		}
		scanner := bufio.NewScanner(&buf)
		for scanner.Scan() {
			var line struct{ Message string }
			if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
				t.Errorf("unreadable log line %q: %v", scanner.Text(), err)
				continue
			}
			balance[line.Message]++
		}
		for message, count := range balance {
			if count > 0 {
				t.Errorf("unexpected log line %q (%d times)", message, count)
			}
			if count < 0 {
				t.Errorf("expected log line %q did not come", message)
			}
		}
	})
}

func TestStateRoundTrip(t *testing.T) {
	captureLogs(t)
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	want := newState()
	want.Users[1000] = &UserState{
		Rules:       UserRules{ResetMinute: 240, TimeZone: "Europe/Berlin"},
		UsedSeconds: map[string]int64{"2026-12-29": 125},
		HourSeconds: map[string][24]int64{"2026-12-29": {9: 100, 10: 25}},
		Request:     &Request{ID: "r1", SpanMinutes: 60, Note: "homework", Made: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC), State: RequestApproved, GrantedMinutes: 30},
	}

	if err := SaveState(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("state differs (-want +got):\n%s", diff)
	}

	file, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if file.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, want 0600", file.Mode().Perm())
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v, want 0700", dir.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("%d files in state dir, want only the state file", len(entries))
	}
}

func TestLoadStateMissingFileIsEmpty(t *testing.T) {
	captureLogs(t)
	got, err := LoadState(filepath.Join(t.TempDir(), "state.json"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(newState(), got); diff != "" {
		t.Errorf("state differs (-want +got):\n%s", diff)
	}
}

func TestLoadStateCorruptFileIsMovedAside(t *testing.T) {
	for name, content := range map[string]string{
		"garbage":         "{not json",
		"unknown version": `{"version": 99, "users": {}}`,
		"no version":      `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			captureLogs(t, "corrupt state file, starting empty")
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 29, 10, 11, 12, 0, time.UTC)

			got, err := LoadState(path, now)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(newState(), got); diff != "" {
				t.Errorf("state differs (-want +got):\n%s", diff)
			}
			aside, err := os.ReadFile(path + ".corrupt-20261229T101112")
			if err != nil {
				t.Fatalf("corrupt file not moved aside: %v", err)
			}
			if string(aside) != content {
				t.Errorf("moved file content %q, want %q", aside, content)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("corrupt file still at its path: %v", err)
			}
		})
	}
}

func TestReadStateDoesNotMoveCorruptFile(t *testing.T) {
	captureLogs(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := ReadState(path)
	if !errors.Is(err, ErrCorrupt) {
		t.Errorf("error %v, want ErrCorrupt", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "state.json" {
		t.Errorf("directory changed: %v", entries)
	}
}

func TestReadStateDropsNullUsers(t *testing.T) {
	captureLogs(t)
	path := filepath.Join(t.TempDir(), "state.json")
	content := `{"version": 1, "users": {"1": null, "2": {"rules": null, "used_seconds": null}}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadState(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uint32]*UserState{2: {}}
	if diff := cmp.Diff(want, got.Users); diff != "" {
		t.Errorf("users differ (-want +got):\n%s", diff)
	}
}

func TestSaveStateNarrowsExistingDir(t *testing.T) {
	captureLogs(t)
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { // not narrowed by the umask
		t.Fatal(err)
	}

	if err := SaveState(filepath.Join(dir, "state.json"), newState()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v, want 0700", info.Mode().Perm())
	}
}

func TestLoadStateOfAnOldFileHasNoOvertime(t *testing.T) {
	captureLogs(t)
	path := filepath.Join(t.TempDir(), "state.json")
	old := `{"version": 1, "users": {"1000": {"rules": {"reset_minute": 0, "time_zone": "UTC"}, "used_seconds": {"2026-12-29": 125}}}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := LoadState(path, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	want := newState()
	want.Users[1000] = &UserState{Rules: UserRules{TimeZone: "UTC"}, UsedSeconds: map[string]int64{"2026-12-29": 125}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("state differs (-want +got):\n%s", diff)
	}
}
