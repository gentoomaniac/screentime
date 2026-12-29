package client

import (
	"context"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	adminCacheTTL   = 5 * time.Minute
	sudoListTimeout = 5 * time.Second
	// sudoMayRun starts sudo's list of what a user may run; it is absent when the user may run
	// nothing, and sudo is run with the C locale so the text does not change.
	sudoMayRun = "may run the following commands"
)

// AdminChecker tells whether a local account has admin rights, which is reported to the server
// so the parent can see which children can get around the limits.
type AdminChecker interface {
	IsAdmin(ctx context.Context, uid uint32) bool
}

// SudoAdmins asks sudo, and remembers the answer per uid for a while: sudo is slow and polls are
// frequent.
type SudoAdmins struct {
	// username and listSudo are replaced in tests.
	username func(uid uint32) (string, error)
	listSudo func(ctx context.Context, username string) (string, error)
	now      func() time.Time

	mu    sync.Mutex
	cache map[uint32]adminAnswer
}

type adminAnswer struct {
	admin   bool
	checked time.Time
}

// NewSudoAdmins runs `sudo -n -l -U <user>`, which needs root.
func NewSudoAdmins() *SudoAdmins {
	return &SudoAdmins{
		username: func(uid uint32) (string, error) {
			account, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
			if err != nil {
				return "", err
			}
			return account.Username, nil
		},
		listSudo: func(ctx context.Context, username string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, sudoListTimeout)
			defer cancel()
			// --other-user=name, not -U name: a name starting with "-" is never taken as an option.
			cmd := exec.CommandContext(ctx, "sudo", "-n", "-l", "--other-user="+username)
			cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
			out, err := cmd.Output()
			return string(out), err
		},
		now:   time.Now,
		cache: map[uint32]adminAnswer{},
	}
}

// IsAdmin is true if sudo lists any command the account may run. If that can't be found out
// (no such account, sudo missing, too slow) the answer is false.
func (s *SudoAdmins) IsAdmin(ctx context.Context, uid uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, ok := s.cache[uid]; ok && s.now().Sub(cached.checked) < adminCacheTTL {
		return cached.admin
	}

	admin := false
	username, err := s.username(uid)
	if err == nil {
		var out string
		out, err = s.listSudo(ctx, username)
		admin = strings.Contains(out, sudoMayRun)
	}
	if err != nil {
		// sudo may fail for an account without rights too, so this is not an error.
		log.Debug().Err(err).Uint32("uid", uid).Msg("could not list sudo rights, taking the account as no admin")
	}
	s.cache[uid] = adminAnswer{admin: admin, checked: s.now()}
	return admin
}
