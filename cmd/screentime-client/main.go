// Command screentime-client is the client side of screentime, see design/client.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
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
	Status   statusCmd   `cmd:"" help:"Print the counted time and the status per user from the state file."`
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
	DryRun bool          `help:"Log what would be locked, logged out or notified instead of doing it."`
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
	if !cmd.DryRun {
		if actions, err = client.NewSystemActions(logind); err != nil {
			return err
		}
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
	return client.NewPoller(config, httpClient, counter, client.NewSudoAdmins())
}

type statusCmd struct {
	stateFileFlag
}

func (cmd *statusCmd) Run() error {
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
	Title    string `required:""`
	Body     string
	Critical bool `help:"Urgent: the notification stays until dismissed."`
}

func (cmd *notifyCmd) Run() error {
	// The service that runs this kills it after a timeout, so none is needed here.
	return client.Notify(context.Background(), cmd.Title, cmd.Body, cmd.Critical)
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
