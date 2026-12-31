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

// PruneHistory deletes the history older than the retention setting, for every child, and all but
// what the limits need for the children with statistics off. The log of the computers' actions
// goes after 30 days whatever the setting. The shortest retention is 90 days,
// so the current and previous budget day that enforcement needs, and a running grant (which ends
// after now), are always newer than its cutoff.
func PruneHistory(ctx context.Context, db *store.Store, location *time.Location, now time.Time) error {
	return db.InTx(ctx, func(tx *store.Tx) error {
		retention, err := tx.Retention()
		if err != nil {
			return err
		}
		if err := tx.PruneEvents(now.Add(-eventRetention)); err != nil {
			return err
		}
		cutoff, retentionPrunes := retention.Cutoff(now)
		children, err := tx.Children()
		if err != nil {
			return err
		}
		for _, child := range children {
			switch {
			case !child.Statistics:
				err = dropHistoryBeyondEnforcement(tx, child, location, now)
			case retentionPrunes:
				err = tx.PruneHistory(child.ID, cutoff.In(location).Format(time.DateOnly), cutoff, now)
			}
			if err != nil {
				return fmt.Errorf("child %q: %w", child.Name, err)
			}
		}
		return nil
	})
}

// dropHistoryBeyondEnforcement deletes all of the child's history but its current and previous
// budget day, which the limits use, and its hourly use. Grants and requests are cut at the start
// of the previous budget day, the child's reset time on its date. A grant that is running ends
// after now, so it is newer than that; the requests still in use stay (see Tx.PruneHistory).
func dropHistoryBeyondEnforcement(tx *store.Tx, child store.Child, location *time.Location, now time.Time) error {
	_, status, err := budgetStatus(tx, child, store.Login{ChildID: child.ID}, location, now)
	if err != nil {
		return err
	}
	today, err := time.ParseInLocation(time.DateOnly, status.BudgetDay, location)
	if err != nil {
		return err
	}
	previous := today.AddDate(0, 0, -1)
	previousStart := time.Date(previous.Year(), previous.Month(), previous.Day(), 0, child.Rules.ResetMinute, 0, 0, location)
	if err := tx.PruneHistory(child.ID, previous.Format(time.DateOnly), previousStart, now); err != nil {
		return err
	}
	return tx.DeleteHourUsage(child.ID)
}
