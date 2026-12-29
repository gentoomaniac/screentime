package client

import (
	"context"
	"errors"
	"testing"
	"time"
)

type sudoTest struct {
	admins  *SudoAdmins
	now     time.Time
	output  string
	err     error
	listed  []string
	missing bool // no account for the uid
}

func newSudoTest(t *testing.T) *sudoTest {
	captureLogs(t)
	s := &sudoTest{now: noon}
	s.admins = &SudoAdmins{
		username: func(uint32) (string, error) {
			if s.missing {
				return "", errors.New("no such user")
			}
			return "anna", nil
		},
		listSudo: func(_ context.Context, username string) (string, error) {
			s.listed = append(s.listed, username)
			return s.output, s.err
		},
		now:   func() time.Time { return s.now },
		cache: map[uint32]adminAnswer{},
	}
	return s
}

func TestIsAdmin(t *testing.T) {
	for name, tc := range map[string]struct {
		output  string
		err     error
		missing bool
		want    bool
	}{
		"may run commands": {output: "User anna may run the following commands on host:\n    (ALL : ALL) ALL\n", want: true},
		"not allowed":      {output: "User anna is not allowed to run sudo on host.\n", want: false},
		"sudo fails":       {err: errors.New("exit status 1"), want: false},
		"sudo missing":     {err: errors.New(`exec: "sudo": executable file not found`), want: false},
		"no account":       {missing: true, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSudoTest(t)
			s.output, s.err, s.missing = tc.output, tc.err, tc.missing
			if got := s.admins.IsAdmin(context.Background(), 1000); got != tc.want {
				t.Errorf("IsAdmin = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsAdminCachesFiveMinutes(t *testing.T) {
	s := newSudoTest(t)
	s.output = "User anna may run the following commands on host:\n"
	ctx := context.Background()

	s.admins.IsAdmin(ctx, 1000)
	s.now = s.now.Add(4*time.Minute + 59*time.Second)
	if !s.admins.IsAdmin(ctx, 1000) || len(s.listed) != 1 {
		t.Fatalf("listed %v after 4:59, want one cached answer", s.listed)
	}

	s.output = "User anna is not allowed to run sudo on host.\n"
	s.now = s.now.Add(time.Second)
	if s.admins.IsAdmin(ctx, 1000) {
		t.Error("still admin after the cache expired and sudo said no")
	}
	if len(s.listed) != 2 {
		t.Errorf("listed %v, want a second call after 5 minutes", s.listed)
	}
}

func TestIsAdminCachesPerUID(t *testing.T) {
	s := newSudoTest(t)
	s.output = "User anna may run the following commands on host:\n"
	s.admins.IsAdmin(context.Background(), 1000)
	s.admins.IsAdmin(context.Background(), 1001)
	if len(s.listed) != 2 {
		t.Errorf("listed %v, want one call per uid", s.listed)
	}
}
