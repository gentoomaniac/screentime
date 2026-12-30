package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// fakeRun records the command SystemActions would run.
type fakeRun struct {
	env      []string
	name     string
	args     []string
	deadline bool
	// timeLeft is how long the deadline of the call was away when it was made.
	timeLeft time.Duration
	err      error
	called   bool
	// release, if set, is waited for before the call returns.
	release chan struct{}
}

func (f *fakeRun) run(ctx context.Context, env []string, name string, args ...string) error {
	var at time.Time
	at, f.deadline = ctx.Deadline()
	f.timeLeft = time.Until(at)
	f.called, f.env, f.name, f.args = true, env, name, args
	if f.release != nil {
		<-f.release
	}
	return f.err
}

func newTestActions(run *fakeRun) *SystemActions {
	return &SystemActions{
		self: "/usr/bin/screentime-client",
		lookupUser: func(uid uint32) (string, error) {
			if uid != 1000 {
				return "", errors.New("unknown user")
			}
			return "kid", nil
		},
		run: run.run,
	}
}

func TestNotifyDesktopRunsOwnBinaryAsTheUser(t *testing.T) {
	captureLogs(t)
	run := &fakeRun{}

	if err := newTestActions(run).NotifyDesktop(t.Context(), 1000, Notice{Title: "Screen time", Body: "-5 minutes left", Critical: true}); err != nil {
		t.Fatal(err)
	}

	wantArgs := []string{"-u", "kid", "--", "/usr/bin/screentime-client", "notify", "--title=Screen time", "--body=-5 minutes left", "--critical"}
	wantEnv := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"XDG_RUNTIME_DIR=/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
	}
	if run.name != "runuser" || !run.deadline {
		t.Errorf("ran %q with a deadline %v, want runuser with a deadline", run.name, run.deadline)
	}
	if diff := cmp.Diff(wantArgs, run.args); diff != "" {
		t.Errorf("args differ (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantEnv, run.env); diff != "" {
		t.Errorf("environment differs (-want +got):\n%s", diff)
	}
}

func TestNotifyDesktopWithAnActionDoesNotHoldUpTheCaller(t *testing.T) {
	captureLogs(t, "desktop notification with an action failed")
	run := &fakeRun{release: make(chan struct{}), err: errors.New("exit status 1")}
	actions := newTestActions(run)

	// The helper blocks, as it does while waiting for the click: the call must still return.
	err := actions.NotifyDesktop(t.Context(), 1000, Notice{Title: "Screen time", Body: "10 minutes left", AskForTime: true})
	close(run.release)
	actions.Wait()

	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"-u", "kid", "--", "/usr/bin/screentime-client", "notify", "--title=Screen time", "--body=10 minutes left", "--ask-for-time"}
	if diff := cmp.Diff(wantArgs, run.args); diff != "" {
		t.Errorf("args differ (-want +got):\n%s", diff)
	}
	// Long enough for the click to be awaited, so the 5 s of a plain notification would be too short.
	if !run.deadline || run.timeLeft < askActionWait {
		t.Errorf("helper has a deadline %v with %v left, want one beyond %v", run.deadline, run.timeLeft, askActionWait)
	}
}

func TestNotifyDesktopNormalUrgencyHasNoFlag(t *testing.T) {
	captureLogs(t)
	run := &fakeRun{}

	if err := newTestActions(run).NotifyDesktop(t.Context(), 1000, Notice{Title: "t", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	if got := run.args[len(run.args)-1]; got != "--body=b" {
		t.Errorf("last arg %q, want the body: no --critical", got)
	}
}

func TestNotifyDesktopFailures(t *testing.T) {
	captureLogs(t)
	run := &fakeRun{err: errors.New("no bus")}
	if err := newTestActions(run).NotifyDesktop(t.Context(), 1000, Notice{Title: "t", Body: "b"}); err == nil {
		t.Error("want the helper's failure")
	}

	run = &fakeRun{}
	if err := newTestActions(run).NotifyDesktop(t.Context(), 4242, Notice{Title: "t", Body: "b"}); err == nil {
		t.Error("want an error for an unknown user")
	}
	if run.called {
		t.Error("ran a command for an unknown user")
	}
}

func TestTTYPath(t *testing.T) {
	captureLogs(t)
	for tty, want := range map[string]string{
		"/dev/pts/3":  "/dev/pts/3",
		"/dev/tty2":   "/dev/tty2",
		"tty2":        "/dev/tty2",
		"pts/0":       "/dev/pts/0",
		"/dev/ttyS0":  "/dev/ttyS0",
		"/dev/pts//3": "/dev/pts/3",
	} {
		got, err := ttyPath(tty)
		if err != nil || got != want {
			t.Errorf("ttyPath(%q) = %q, %v; want %q", tty, got, err, want)
		}
	}
	for _, tty := range []string{
		"", "ssh", "/etc/passwd", "/dev/sda", "/dev/null", "/dev/pts", "/dev/pts/../sda",
		"../etc/passwd", "/dev/../etc/passwd", "/dev/tty/../sda", "/dev/shm/tty1",
	} {
		if got, err := ttyPath(tty); err == nil {
			t.Errorf("ttyPath(%q) = %q, want an error", tty, got)
		}
	}
}

func TestWriteToCharDevice(t *testing.T) {
	captureLogs(t)
	// A pty master is a character device that, like a terminal, can be waited on.
	null, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if err := writeToCharDevice(null, "hello"); err != nil {
		t.Errorf("writing to a character device: %v", err)
	}

	path := filepath.Join(t.TempDir(), "plain")
	plain, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if err := writeToCharDevice(plain, "hello"); err == nil {
		t.Error("wrote to a regular file")
	}
	if content, _ := os.ReadFile(path); len(content) != 0 {
		t.Errorf("regular file holds %q, want nothing", content)
	}
}

func TestWriteTTYRefusesOtherPaths(t *testing.T) {
	captureLogs(t)
	if err := writeTTY(filepath.Join(t.TempDir(), "tty1"), "hello"); err == nil {
		t.Error("wrote outside /dev")
	}
}

func TestRunCommandKillsTheWholeGroupOnTimeout(t *testing.T) {
	captureLogs(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	// The background sleep keeps the output open, like runuser's child does.
	script := "sleep 30 & echo $! > " + pidFile + "; wait"
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- runCommand(ctx, nil, "/bin/sh", "-c", script) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("want an error for the killed command")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCommand still waiting 3 s after its timeout")
	}

	content, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	// A killed process is only gone once it is reaped (by init), which takes a moment.
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("process %d of the command's group is still running", pid)
}

func TestRunCommandReportsOutputOfAFailure(t *testing.T) {
	captureLogs(t)
	err := runCommand(t.Context(), nil, "/bin/sh", "-c", "echo no bus >&2; exit 3")
	if err == nil || !strings.Contains(err.Error(), "no bus") {
		t.Errorf("error %v, want one with the command's output", err)
	}
}

func TestWriteWithDeadlineGivesUpOnAFullTerminal(t *testing.T) {
	captureLogs(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close() // never read from
	defer writer.Close()
	chunk := strings.Repeat("x", 1<<16)
	for {
		writer.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
		if _, err := writer.WriteString(chunk); err != nil {
			break // full
		}
	}

	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- writeWithDeadline(writer, "hello", 100*time.Millisecond) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("giving up should be quiet, got %v", err)
		}
		if time.Since(start) < 90*time.Millisecond {
			t.Errorf("returned after %v, before the deadline: the write did not block, test is void", time.Since(start))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("write still blocked 3 s after its deadline")
	}
}
