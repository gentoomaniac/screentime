package main

import (
	"bytes"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/screentime/pkg/client"
	"github.com/gentoomaniac/screentime/pkg/rules"
)

// fakeSyslog records what is logged, per level.
type fakeSyslog struct{ lines []string }

func (f *fakeSyslog) record(level, m string) error {
	f.lines = append(f.lines, level+" "+m)
	return nil
}
func (f *fakeSyslog) Write(p []byte) (int, error) { return len(p), f.record("write", string(p)) }
func (f *fakeSyslog) Debug(m string) error        { return f.record("debug", m) }
func (f *fakeSyslog) Info(m string) error         { return f.record("info", m) }
func (f *fakeSyslog) Warning(m string) error      { return f.record("warning", m) }
func (f *fakeSyslog) Err(m string) error          { return f.record("err", m) }
func (f *fakeSyslog) Emerg(m string) error        { return f.record("emerg", m) }
func (f *fakeSyslog) Crit(m string) error         { return f.record("crit", m) }

// blockingSyslog is a syslog that never takes a line, until released.
type blockingSyslog struct{ release chan struct{} }

func (b blockingSyslog) block(string) error { <-b.release; return nil }
func (b blockingSyslog) Write(p []byte) (int, error) {
	<-b.release
	return len(p), nil
}
func (b blockingSyslog) Debug(m string) error   { return b.block(m) }
func (b blockingSyslog) Info(m string) error    { return b.block(m) }
func (b blockingSyslog) Warning(m string) error { return b.block(m) }
func (b blockingSyslog) Err(m string) error     { return b.block(m) }
func (b blockingSyslog) Emerg(m string) error   { return b.block(m) }
func (b blockingSyslog) Crit(m string) error    { return b.block(m) }

// pamCmd is the check as pam_exec runs it for the current user and service sshd, with no client
// running, on a state file that writeState makes (or leaves out), and with dial for syslog. The
// globals it replaces are restored when the test ends, after the checks left running have.
func pamCmd(t *testing.T, writeState func(path string, uid uint32), dial func(string) (zerolog.SyslogWriter, error)) checkCmd {
	t.Helper()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	uid, err := strconv.ParseUint(me.Uid, 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(os.Getenv("TMPDIR"), "ck")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	stateFile := filepath.Join(dir, "state.json")
	writeState(stateFile, uint32(uid))

	previousDial, previousLookup, previousLogger, previousLevel := dialSyslog, lookupUID, log.Logger, zerolog.GlobalLevel()
	dialSyslog = dial
	t.Cleanup(func() {
		checks.Wait()
		dialSyslog, lookupUID, log.Logger = previousDial, previousLookup, previousLogger
		zerolog.SetGlobalLevel(previousLevel)
	})
	zerolog.SetGlobalLevel(zerolog.ErrorLevel) // the default of the command line

	cmd := checkCmd{
		User:    me.Username,
		Socket:  filepath.Join(dir, "none.sock"),
		Service: "sshd",
	}
	cmd.StateFile = stateFile
	return cmd
}

// pamCheck runs the check and returns what it allowed, wrote to stderr and to syslog.
func pamCheck(t *testing.T, writeState func(path string, uid uint32)) (allowed bool, stderr string, syslogged []string) {
	t.Helper()
	syslogWriter := &fakeSyslog{}
	cmd := pamCmd(t, writeState, func(string) (zerolog.SyslogWriter, error) { return syslogWriter, nil })
	var out bytes.Buffer
	allowed = cmd.check(&out, 5*time.Second)
	return allowed, out.String(), syslogWriter.lines
}

func TestCheckAllowsAtTheDeadlineWithoutLoggingWhenSyslogHangs(t *testing.T) {
	release := make(chan struct{})
	cmd := pamCmd(t, func(path string, _ uint32) {
		if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
	}, func(string) (zerolog.SyslogWriter, error) { return blockingSyslog{release}, nil })
	t.Cleanup(func() { close(release) }) // runs before the restore that waits for the check

	var out bytes.Buffer
	started := time.Now()
	allowed := cmd.check(&out, 50*time.Millisecond)

	if !allowed {
		t.Error("a check that ran out of time denied the login")
	}
	if out.Len() != 0 {
		t.Errorf("stderr %q, want nothing", out.String())
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("check took %v, want about the deadline", took)
	}
}

func TestCheckAllowsAtTheDeadlineWhenTheUserLookupHangs(t *testing.T) {
	release := make(chan struct{})
	cmd := pamCmd(t, func(string, uint32) {}, func(string) (zerolog.SyslogWriter, error) { return &fakeSyslog{}, nil })
	lookupUID = func(string) (uint32, bool, error) {
		<-release
		return 0, false, nil
	}
	t.Cleanup(func() { close(release) })

	allowed := cmd.check(io.Discard, 50*time.Millisecond)

	if !allowed {
		t.Error("a check that ran out of time denied the login")
	}
}

func TestCheckUnderPAMWritesOnlyTheDenialToStderr(t *testing.T) {
	allowed, stderr, syslogged := pamCheck(t, func(path string, uid uint32) {
		state := client.State{Version: 1, Users: map[uint32]*client.UserState{uid: {
			Rules: client.UserRules{TimeZone: "UTC"},
			Answer: &client.Answer{
				Rules: rules.RuleSet{
					BudgetMinutes: make([]int, 7),
					Allowed:       make([][]rules.Window, 7),
					Denied:        make([][]rules.Window, 7),
				},
				BudgetDay: "2026-01-01",
			},
		}}}
		if err := client.SaveState(path, state); err != nil {
			t.Fatal(err)
		}
	})

	if allowed {
		t.Error("a user with no budget was allowed")
	}
	if want := "Screen time is used up for today.\n"; stderr != want {
		t.Errorf("stderr %q, want only the denial %q", stderr, want)
	}
	if len(syslogged) == 0 {
		t.Error("nothing was logged to syslog")
	}
}

func TestCheckUnderPAMLogsErrorsToSyslogNotToStderr(t *testing.T) {
	allowed, stderr, syslogged := pamCheck(t, func(path string, _ uint32) {
		if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
	})

	if !allowed {
		t.Error("a corrupt state file denied the login")
	}
	if stderr != "" {
		t.Errorf("stderr %q, want nothing", stderr)
	}
	if !strings.Contains(strings.Join(syslogged, "\n"), "state file unusable, allowing the login") {
		t.Errorf("syslog %q lacks the error about the state file", syslogged)
	}
}

// TestCommandLineIsValid parses the real command line: a flag declared twice (the logging flags
// are shared by all commands) only shows when kong builds the parser.
func TestCommandLineIsValid(t *testing.T) {
	for _, args := range [][]string{
		{"status", "--json"},
		{"status", "--json", "kid"},
		{"request", "60", "--note", "homework"},
		{"notify", "--title=Screen time", "--ask-for-time"},
		{"--no-log-json", "run", "--dry-run"},
	} {

		parser, err := kong.New(&commands, kong.Vars{"version": "test", "commit": "test", "binName": "test", "builtBy": "test", "date": "test"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.Parse(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}
