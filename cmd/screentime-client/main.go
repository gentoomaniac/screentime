// Command screentime-client is the client side of screentime, see design/client.md.
package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/alecthomas/kong"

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
	Status   statusCmd   `cmd:"" help:"Print the counted time from the state file."`
	Sessions sessionsCmd `cmd:"" hidden:"" help:"List the logind sessions, to check the adapter."`
}

type stateFileFlag struct {
	StateFile string `default:"/var/lib/screentime/state.json" help:"Where the counted time is kept."`
}

type runCmd struct {
	stateFileFlag
	Tick time.Duration `default:"5s" help:"How often the time passed is counted."`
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
	return client.NewCounter(logind, client.SystemClock(), state, cmd.Tick).Run(ctx, cmd.StateFile)
}

type statusCmd struct {
	stateFileFlag
}

func (cmd *statusCmd) Run() error {
	state, err := client.ReadState(cmd.StateFile) // read-only: only run moves a corrupt file aside
	if err != nil {
		return err
	}
	for _, uid := range slices.Sorted(maps.Keys(state.Users)) {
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
