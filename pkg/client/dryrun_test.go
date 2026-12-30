package client

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestDryRunOnlyLogs(t *testing.T) {
	var buf bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = previous })

	var actions Actions = DryRun{}
	for _, err := range []error{
		actions.LockSession(t.Context(), "1"),
		actions.TerminateSession(t.Context(), "2"),
		actions.NotifyDesktop(t.Context(), 1000, Notice{Title: "Screen time", Body: "10 minutes left", Critical: true}),
		actions.WriteTTY("/dev/pts/3", "bye"),
	} {
		if err != nil {
			t.Error(err)
		}
	}

	var messages []string
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		var entry struct{ Level, Message string }
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if entry.Level != "info" {
			t.Errorf("logged %q at %s, want info", entry.Message, entry.Level)
		}
		messages = append(messages, entry.Message)
	}
	want := []string{
		"dry run: would lock session",
		"dry run: would terminate session",
		"dry run: would show desktop notification",
		"dry run: would write terminal message",
	}
	if diff := cmp.Diff(want, messages); diff != "" {
		t.Errorf("log differs (-want +got):\n%s", diff)
	}
}
