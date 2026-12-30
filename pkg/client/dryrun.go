package client

import (
	"context"

	"github.com/rs/zerolog/log"
)

// DryRun is Actions that only log what would be done, to see what the client would do on a
// machine without doing it.
type DryRun struct{}

func (DryRun) LockSession(_ context.Context, id string) error {
	log.Info().Str("session", id).Msg("dry run: would lock session")
	return nil
}

func (DryRun) TerminateSession(_ context.Context, id string) error {
	log.Info().Str("session", id).Msg("dry run: would terminate session")
	return nil
}

func (DryRun) NotifyDesktop(_ context.Context, uid uint32, notice Notice) error {
	log.Info().Uint32("uid", uid).Str("title", notice.Title).Str("body", notice.Body).Bool("critical", notice.Critical).
		Bool("ask_for_time", notice.AskForTime).Msg("dry run: would show desktop notification")
	return nil
}

func (DryRun) WriteTTY(tty, message string) error {
	log.Info().Str("tty", tty).Str("message", message).Msg("dry run: would write terminal message")
	return nil
}
