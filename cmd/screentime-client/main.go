// Command screentime-client is the client side of screentime, see design/client.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/syslog"
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/screentime/pkg/cli"
	"github.com/gentoomaniac/screentime/pkg/client"
	"github.com/gentoomaniac/screentime/pkg/logging"
)

// Set by goreleaser at build time.
var (
	version = "unknown"
	commit  = "unknown"
	binName = "screentime-client"
	builtBy = "unknown"
	date    = "unknown"
)

var commands struct {
	logging.LoggingConfig

	Version cli.VersionFlag `short:"V" help:"Display version."`

	Run      runCmd      `cmd:"" help:"Watch sessions and count the time until stopped."`
	Status   statusCmd   `cmd:"" help:"Print the counted time and the status per user from the state file; with --json ask the running client about one user."`
	Request  requestCmd  `cmd:"" help:"Ask for more time; the parent answers on the web page."`
	Check    checkCmd    `cmd:"" help:"Ask whether a user may log in; exit 0 allows, 1 denies. For pam_exec, see docs/pam.md."`
	Sessions sessionsCmd `cmd:"" hidden:"" help:"List the logind sessions, to check the adapter."`
	Notify   notifyCmd   `cmd:"" hidden:"" help:"Show a desktop notification; run by the service as the user."`
}

type stateFileFlag struct {
	StateFile string `default:"/var/lib/screentime/state.json" help:"Where the counted time is kept."`
}

type runCmd struct {
	stateFileFlag
	Config string        `default:"/etc/screentime/client.toml" help:"Server address and token; without it nothing is polled."`
	Tick   time.Duration `default:"1s" help:"How often the time passed is counted and the limits are enforced."`
	Socket string        `default:"/run/screentime/check.sock" help:"Where the PAM login check asks; anyone may ask about themselves, root about anyone."`
	DryRun bool          `help:"Stay in test mode whatever the server says: log what would be locked, logged out or notified instead of doing it."`
}

func (cmd *runCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	state, err := client.LoadState(cmd.StateFile, time.Now())
	if err != nil {
		return err
	}
	logind, err := client.ConnectLogind()
	if err != nil {
		return err
	}
	clock := client.SystemClock()
	counter := client.NewCounter(logind, clock, state, cmd.Tick)

	var actions client.Actions = client.DryRun{}
	if cmd.DryRun {
		// The server's mode is still kept and reported, but not applied.
		counter.ForceTestMode()
	} else {
		system, err := client.NewSystemActions(logind)
		if err != nil {
			return err
		}
		actions = system
		// The context ends first and kills the notification helpers; this waits for them to go.
		defer system.Wait()
	}

	var background sync.WaitGroup
	// A socket that can't be made is logged, not fatal: counting and enforcing go on, and the
	// login check falls back to the state file.
	if listener, err := client.ListenCheckSocket(cmd.Socket); err != nil {
		log.Error().Err(err).Msg("no login check socket")
	} else {
		server := client.NewCheckServer(counter, client.SystemUIDLookup, clock.Wall)
		background.Go(func() { server.Serve(ctx, listener) })
	}
	var takeCommands func() []client.PendingCommand
	if poller := cmd.poller(counter); poller != nil {
		takeCommands = poller.TakeCommands
		background.Go(func() { poller.Run(ctx) })
	}
	enforcer := client.NewEnforcer(logind, counter, takeCommands, actions, clock, cmd.Tick)
	background.Go(func() { enforcer.Run(ctx) })
	err = counter.Run(ctx, cmd.StateFile)
	stop() // Run may return early; the poller and the enforcer must not outlive it
	background.Wait()
	return err
}

// poller returns nil if there is no usable config. Counting goes on without it, from the local
// state alone, so a broken config is logged, not fatal.
func (cmd *runCmd) poller(counter *client.Counter) *client.Poller {
	config, err := client.LoadConfig(cmd.Config)
	if errors.Is(err, fs.ErrNotExist) {
		log.Warn().Str("config", cmd.Config).Msg("no config file, not polling the server")
		return nil
	}
	if err != nil {
		log.Error().Err(err).Msg("unusable config, not polling the server")
		return nil
	}
	httpClient, err := config.HTTPClient()
	if err != nil {
		log.Error().Err(err).Msg("unusable config, not polling the server")
		return nil
	}
	return client.NewPoller(config, httpClient, counter, client.NewSudoAdmins(), client.GatherSystemInfo(client.OSSource{}, version))
}

type statusCmd struct {
	stateFileFlag
	JSON   bool   `help:"Print one JSON line about the user (default: the caller; only root may name another), as the applet reads it."`
	User   string `arg:"" optional:"" help:"With --json: the user to report on."`
	Socket string `default:"/run/screentime/check.sock" help:"Where the running client answers."`
}

func (cmd *statusCmd) Run() error {
	if cmd.JSON {
		return cmd.printJSON(os.Stdout)
	}
	state, err := client.ReadState(cmd.StateFile) // read-only: only run moves a corrupt file aside
	if err != nil {
		return err
	}
	now := time.Now()
	for _, uid := range slices.Sorted(maps.Keys(state.Users)) {
		status, err := state.Status(uid, now)
		switch {
		case err != nil:
			fmt.Printf("uid %d  status unknown: %v\n", uid, err)
		case !status.Managed:
			fmt.Printf("uid %d  unmanaged\n", uid)
		case status.Allowed:
			fmt.Printf("uid %d  managed, allowed, %d min left\n", uid, status.MinutesLeft)
		default:
			fmt.Printf("uid %d  managed, not allowed (%s), %d min left\n", uid, status.Reason, status.MinutesLeft)
		}
		if err == nil && status.GrantActive {
			grant := state.Users[uid].Answer.Grant
			kind := "doesn't count"
			if grant.Counts {
				kind = "counts"
			}
			fmt.Printf("uid %d  unlocked until %s (%s toward the limit)\n", uid, grant.Until.In(state.Users[uid].Rules.Location()).Format("15:04"), kind)
		}
		used := state.Users[uid].UsedSeconds
		for _, day := range slices.Sorted(maps.Keys(used)) {
			fmt.Printf("uid %d  %s  %d min\n", uid, day, used[day]/60)
		}
	}
	return nil
}

// printJSON asks the running client, and without an answer reads the state file as plain
// `status` does, which only root can.
func (cmd *statusCmd) printJSON(out io.Writer) error {
	report, err := client.ReportFor(context.Background(), cmd.Socket, cmd.StateFile, cmd.User, uint32(os.Getuid()), lookupUID, time.Now())
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

type requestCmd struct {
	Span   string `arg:"" enum:"15,30,60,120,180,day" help:"How much time: 15, 30, 60, 120 or 180 minutes, or day for the rest of the day."`
	Note   string `help:"Why, in at most 200 characters."`
	Socket string `default:"/run/screentime/check.sock" help:"Where the running client answers."`
}

func (cmd *requestCmd) Run() error {
	return client.AskRequest(context.Background(), cmd.Socket, cmd.Span, cmd.Note)
}

type checkCmd struct {
	stateFileFlag
	User    string `arg:"" optional:"" env:"PAM_USER" help:"Account to check; pam_exec sets PAM_USER."`
	Socket  string `default:"/run/screentime/check.sock" help:"Where the running client answers."`
	Service string `env:"PAM_SERVICE" hidden:"" help:"The PAM service asking, for the log only."`
}

// checkDeadline bounds the whole check, user lookup and logging included: either can hang (an
// unreachable directory service, a stuck syslog), and a hung check must not hold up a login.
const checkDeadline = 5 * time.Second

func (cmd *checkCmd) Run() error {
	if !cmd.check(os.Stderr, checkDeadline) {
		os.Exit(1)
	}
	return nil
}

var (
	// dialSyslog and lookupUID are replaced in tests.
	dialSyslog = func(tag string) (zerolog.SyslogWriter, error) {
		return syslog.New(syslog.LOG_AUTH|syslog.LOG_INFO, tag)
	}
	lookupUID = client.SystemUIDLookup

	// checks is the work left behind by checks that ran past their deadline, for tests to wait on.
	checks sync.WaitGroup
)

// check tells whether the login is allowed, and writes the reason of a denial to stderr. If it
// takes longer than deadline it allows at once, without logging (which may be what hangs): the
// work is left to finish or hang on its own, and the process exits.
func (cmd *checkCmd) check(stderr io.Writer, deadline time.Duration) bool {
	allowed := make(chan bool, 1)
	checks.Go(func() { allowed <- cmd.decide(stderr) })
	select {
	case verdict := <-allowed:
		return verdict
	case <-time.After(deadline):
		return true
	}
}

// decide is check without the deadline. When asked by PAM (PAM_SERVICE is set) the denial is the
// only thing it writes to stderr: pam_exec with "stdout" shows the command's stderr at the login
// prompt, so the log goes to syslog instead, and stays on stderr only if syslog can't be reached.
func (cmd *checkCmd) decide(stderr io.Writer) bool {
	if cmd.Service != "" {
		if syslogWriter, err := dialSyslog("screentime-check"); err != nil {
			log.Error().Err(err).Msg("syslog unreachable, logging to stderr")
		} else {
			log.Logger = zerolog.New(zerolog.SyslogLevelWriter(syslogWriter)).With().Timestamp().Logger()
			zerolog.SetGlobalLevel(min(zerolog.GlobalLevel(), zerolog.InfoLevel))
		}
	}
	loginCheck := client.NewLoginCheck(cmd.Socket, cmd.StateFile)
	loginCheck.Lookup = lookupUID
	verdict := loginCheck.Check(context.Background(), cmd.User)
	log.Info().Str("user", cmd.User).Str("service", cmd.Service).Bool("allowed", verdict.Allowed).Str("reason", verdict.Reason).Msg("login check")
	if !verdict.Allowed {
		fmt.Fprintln(stderr, verdict.Message())
	}
	return verdict.Allowed
}

type sessionsCmd struct{}

func (cmd *sessionsCmd) Run() error {
	logind, err := client.ConnectLogind()
	if err != nil {
		return err
	}
	sessions, err := logind.Sessions(context.Background())
	if err != nil {
		return err
	}
	for _, s := range sessions {
		fmt.Printf("%+v\n", s)
	}
	return nil
}

type notifyCmd struct {
	Title      string `required:""`
	Body       string
	Critical   bool   `help:"Urgent: the notification stays until dismissed."`
	AskForTime bool   `help:"Add the action \"Ask for more time\" and wait up to 60 s for a click, which asks for 30 minutes."`
	Socket     string `default:"/run/screentime/check.sock" help:"Where the running client answers a request."`
}

func (cmd *notifyCmd) Run() error {
	// The service that runs this kills it after a timeout, so none is needed here.
	return client.Notify(context.Background(), client.Notice{Title: cmd.Title, Body: cmd.Body, Critical: cmd.Critical, AskForTime: cmd.AskForTime}, cmd.Socket)
}

func main() {
	ctx := kong.Parse(&commands, kong.UsageOnError(), kong.Vars{
		"version": version,
		"commit":  commit,
		"binName": binName,
		"builtBy": builtBy,
		"date":    date,
	})
	logging.Setup(&commands.LoggingConfig)
	if err := ctx.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
