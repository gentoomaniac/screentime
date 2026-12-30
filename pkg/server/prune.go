package server

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/screentime/pkg/store"
)

const pruneInterval = 24 * time.Hour

// RunPruner deletes the history older than the retention once at start and then every 24 hours,
// until ctx ends. A failed run is logged and tried again at the next one.
func RunPruner(ctx context.Context, db *store.Store, location *time.Location, now func() time.Time) {
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()
	for {
		if err := PruneHistory(ctx, db, location, now()); err != nil {
			log.Error().Err(err).Msg("pruning the history")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// PruneHistory deletes the history older than the retention setting, for every child. The
// shortest retention is 90 days, so the current and previous budget day that enforcement needs,
// and a running grant (which ends after now), are always newer than the cutoff.
func PruneHistory(ctx context.Context, db *store.Store, location *time.Location, now time.Time) error {
	return db.InTx(ctx, func(tx *store.Tx) error {
		retention, err := tx.Retention()
		if err != nil {
			return err
		}
		cutoff, pruning := retention.Cutoff(now)
		if !pruning {
			return nil
		}
		children, err := tx.Children()
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := tx.PruneHistory(child.ID, cutoff.In(location).Format(time.DateOnly), cutoff, now); err != nil {
				return fmt.Errorf("child %q: %w", child.Name, err)
			}
		}
		return nil
	})
}
