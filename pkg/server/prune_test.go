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

func TestPruneWithStatisticsOffKeepsOnlyTheCurrentAndPreviousDayWhateverTheRetention(t *testing.T) {
	e := newEnv(t)
	e.fillHistory()
	e.inTx(func(tx *store.Tx) error {
		if err := tx.SetRetention(store.RetentionForever); err != nil {
			return err
		}
		return tx.SetStatistics(e.anna.ID, false)
	})

	if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
		t.Fatal(err)
	}

	// The grant that ended exactly a year ago is gone too; the running one stays.
	want := history{UsageDays: historyDays[2:], GrantsUntil: []time.Time{e.now.Add(time.Hour)}}
	if diff := cmp.Diff(want, e.readHistory()); diff != "" {
		t.Errorf("history after pruning (-want +got):\n%s", diff)
	}
}

func TestPruneWithStatisticsOffUsesTheChildsBudgetDay(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	// Reset at 04:00: at 02:00 the current budget day is still the 28th, so the 27th is the
	// previous one and is kept, the 26th is not.
	e.updateAnna(func(c *store.Child) { c.Rules.ResetMinute = 240 })
	e.inTx(func(tx *store.Tx) error { return tx.SetStatistics(e.anna.ID, false) })
	e.now = time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC)
	for _, day := range []string{"2026-12-26", "2026-12-27", "2026-12-28"} {
		e.poll("desktop", report(1000, day, 5))
	}

	if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
		t.Fatal(err)
	}

	var kept []string
	e.inTx(func(tx *store.Tx) error {
		for _, day := range []string{"2026-12-26", "2026-12-27", "2026-12-28"} {
			if used, err := tx.UsedMinutes(store.Login{ChildID: e.anna.ID}, day); err != nil {
				return err
			} else if used > 0 {
				kept = append(kept, day)
			}
		}
		return nil
	})
	if diff := cmp.Diff([]string{"2026-12-27", "2026-12-28"}, kept); diff != "" {
		t.Errorf("usage days after pruning (-want +got):\n%s", diff)
	}
}

// requestIDs are the ids of Anna's requests in the store, oldest first.
func (e *env) requestIDs() []string {
	e.t.Helper()
	var ids []string
	e.inTx(func(tx *store.Tx) error {
		requests, err := tx.Requests(e.anna.ID)
		for _, request := range requests {
			ids = append(ids, request.ID)
		}
		return err
	})
	return ids
}

// askAnna stores a request of Anna's made ago before e.now and, if answeredAgo is not 0, answers it.
func (e *env) askAnna(id string, ago, answeredAgo time.Duration) {
	e.t.Helper()
	e.inTx(func(tx *store.Tx) error {
		if _, err := tx.OfferRequest(e.anna.ID, store.TimeRequest{ID: id, SpanMinutes: 15, Made: e.now.Add(-ago)}, e.now); err != nil {
			return err
		}
		if answeredAgo == 0 {
			return nil
		}
		_, err := tx.AnswerRequest(e.anna.ID, id, store.RequestDenied, 0, e.now.Add(-answeredAgo))
		return err
	})
}

func TestPruneKeepsTheRequestsInUse(t *testing.T) {
	const day = 24 * time.Hour
	for name, tc := range map[string]struct {
		change func(tx *store.Tx, e *env) error
		age    time.Duration // of the requests, all made this long ago or more
	}{
		"statistics off": {func(tx *store.Tx, e *env) error { return tx.SetStatistics(e.anna.ID, false) }, 3 * day},
		"retention":      {func(tx *store.Tx, e *env) error { return tx.SetRetention(store.Retention90Days) }, 100 * day},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.link("desktop", 1000, nil)
			// Offered under a year of retention; the change comes after, as it would.
			e.askAnna("answered long ago", tc.age+2*day, tc.age+day)
			e.askAnna("answered 12 hours ago", tc.age+day, 12*time.Hour)
			e.askAnna("pending, replaced", tc.age+time.Hour, 0)
			e.askAnna("pending", tc.age, 0)
			e.inTx(func(tx *store.Tx) error { return tc.change(tx, e) })

			if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
				t.Fatal(err)
			}

			want := []string{"answered 12 hours ago", "pending"}
			if diff := cmp.Diff(want, e.requestIDs()); diff != "" {
				t.Errorf("requests after pruning (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPruneWithStatisticsOffCutsGrantsAtTheStartOfThePreviousBudgetDay(t *testing.T) {
	e := newEnv(t)
	e.link("desktop", 1000, nil)
	// Reset at 04:00: at 02:00 on the 29th the current budget day is the 28th, the previous one
	// started on the 27th at 04:00.
	e.updateAnna(func(c *store.Child) { c.Rules.ResetMinute = 240 })
	e.inTx(func(tx *store.Tx) error { return tx.SetStatistics(e.anna.ID, false) })
	e.now = time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC)
	before := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	within := time.Date(2026, 12, 27, 5, 0, 0, 0, time.UTC)
	e.inTx(func(tx *store.Tx) error {
		for _, until := range []time.Time{before, within} {
			if err := tx.SetGrant(e.anna.ID, rules.Grant{Until: until}, until.Add(-time.Minute), ""); err != nil {
				return err
			}
		}
		return nil
	})

	if err := PruneHistory(context.Background(), e.store, time.UTC, e.now); err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff([]time.Time{within}, e.readHistory().GrantsUntil); diff != "" {
		t.Errorf("grants after pruning (-want +got):\n%s", diff)
	}
}
