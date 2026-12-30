package server

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// historyDays are the budget days fillHistory reports use for: one a day older than the 1 year
// retention, the day it reaches back to, and the previous and current budget day.
var historyDays = []string{"2025-12-28", "2025-12-29", "2026-12-28", "2026-12-29"}

// history is what pruning can delete from Anna's logins and grants.
type history struct {
	UsageDays   []string
	HourDays    []string
	GrantsUntil []time.Time
}

func (e *env) readHistory() history {
	e.t.Helper()
	var h history
	e.inTx(func(tx *store.Tx) error {
		logins, err := tx.Logins()
		if err != nil {
			return err
		}
		for _, day := range historyDays {
			if used, err := tx.UsedMinutes(logins[0], day); err != nil {
				return err
			} else if used > 0 {
				h.UsageDays = append(h.UsageDays, day)
			}
			if hours, err := tx.HourMinutes(logins[0].ID, day); err != nil {
				return err
			} else if len(hours) > 0 {
				h.HourDays = append(h.HourDays, day)
			}
		}
		records, err := tx.GrantHistory(e.anna.ID)
		if err != nil {
			return err
		}
		for _, record := range records {
			h.GrantsUntil = append(h.GrantsUntil, record.Until)
		}
		return nil
	})
	return h
}

// fillHistory reports use and hours for each of the historyDays and sets three grants: one that
// ended a second before the retention reaches back, one that ended exactly then, and a running one.
func (e *env) fillHistory() {
	e.t.Helper()
	e.link("desktop", 1000, nil)
	for _, day := range historyDays {
		e.poll("desktop", &screentimev1.LoginReport{
			Uid: 1000, BudgetDay: day, UsedMinutes: 5, Hours: []*screentimev1.HourUsage{{Hour: 9, Minutes: 5}},
		})
	}
	yearAgo := e.now.AddDate(-1, 0, 0)
	e.inTx(func(tx *store.Tx) error {
		for _, until := range []time.Time{yearAgo.Add(-time.Second), yearAgo, e.now.Add(time.Hour)} {
			if err := tx.SetGrant(e.anna.ID, rules.Grant{Until: until}, until.Add(-time.Minute), ""); err != nil {
				return err
			}
		}
		return nil
	})
}

func TestPruneKeepsTheRetentionEdgeTheCurrentAndPreviousDayAndARunningGrant(t *testing.T) {
	e := newEnv(t)
	e.fillHistory()

	if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
		t.Fatal(err)
	}

	want := history{
		UsageDays:   historyDays[1:],
		HourDays:    historyDays[1:],
		GrantsUntil: []time.Time{e.now.AddDate(-1, 0, 0), e.now.Add(time.Hour)},
	}
	if diff := cmp.Diff(want, e.readHistory()); diff != "" {
		t.Errorf("history after pruning (-want +got):\n%s", diff)
	}
}

func TestPruneKeepsEverythingWhenTheRetentionIsForever(t *testing.T) {
	e := newEnv(t)
	e.fillHistory()
	e.inTx(func(tx *store.Tx) error { return tx.SetRetention(store.RetentionForever) })
	want := e.readHistory()

	if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff(want, e.readHistory()); diff != "" {
		t.Errorf("history after pruning (-before +after):\n%s", diff)
	}
	if len(want.UsageDays) != len(historyDays) {
		t.Errorf("usage days before pruning = %v, want all of %v", want.UsageDays, historyDays)
	}
}

func TestPruneUsesTheChosenRetention(t *testing.T) {
	e := newEnv(t)
	e.fillHistory()
	e.inTx(func(tx *store.Tx) error { return tx.SetRetention(store.Retention90Days) })

	if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff(historyDays[2:], e.readHistory().UsageDays); diff != "" {
		t.Errorf("usage days after pruning to 90 days (-want +got):\n%s", diff)
	}
}

func TestPrunerPrunesAtStartAndStopsWithItsContext(t *testing.T) {
	e := newEnv(t)
	e.fillHistory()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		RunPruner(ctx, e.store, time.UTC, func() time.Time { return e.now })
		close(stopped)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for len(e.readHistory().UsageDays) == len(historyDays) {
		if time.Now().After(deadline) {
			t.Fatal("nothing was pruned at start")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-stopped

	if diff := cmp.Diff(historyDays[1:], e.readHistory().UsageDays); diff != "" {
		t.Errorf("usage days after the start-up prune (-want +got):\n%s", diff)
	}
}
