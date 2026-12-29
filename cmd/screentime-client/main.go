// Command screentime-client is the client side of screentime, see design/client.md.
package main

import (
	"github.com/alecthomas/kong"

	gocli "github.com/gentoomaniac/screentime/pkg/cli"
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

var cli struct {
	logging.LoggingConfig

	Version gocli.VersionFlag `short:"V" help:"Display version."`
}

func main() {
	ctx := kong.Parse(&cli, kong.UsageOnError(), kong.Vars{
		"version": version,
		"commit":  commit,
		"binName": binName,
		"builtBy": builtBy,
		"date":    date,
	})
	logging.Setup(&cli.LoggingConfig)
	ctx.Exit(0)
}
