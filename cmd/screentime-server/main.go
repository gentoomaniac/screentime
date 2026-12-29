// Command screentime-server is the server side of screentime, see design/server.md.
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
	binName = "screentime-server"
	builtBy = "unknown"
	date    = "unknown"
)

var cli struct {
	logging.LoggingConfig
	DataConfig

	Version gocli.VersionFlag `short:"V" help:"Display version."`

	Serve       ServeCmd       `cmd:"" help:"Run the server."`
	SetPassword SetPasswordCmd `cmd:"" help:"Set the master password of the web page."`
	AddComputer AddComputerCmd `cmd:"" help:"Add a computer; prints its token and the certificate fingerprint."`
	AddChild    AddChildCmd    `cmd:"" help:"Add a child with 120 minutes a day."`
	LinkLogin   LinkLoginCmd   `cmd:"" help:"Link a login (uid) on a computer to a child."`
	List        ListCmd        `cmd:"" help:"List children, computers and logins."`
}

func main() {
	ctx := kong.Parse(&cli, kong.UsageOnError(), kong.Bind(&cli.DataConfig), kong.Vars{
		"version": version,
		"commit":  commit,
		"binName": binName,
		"builtBy": builtBy,
		"date":    date,
	})
	logging.Setup(&cli.LoggingConfig)
	ctx.FatalIfErrorf(ctx.Run())
}
