package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

func TestRetentionDefaultsToAYearAndKeepsWhatWasChosen(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		if got, err := tx.Retention(); err != nil || got != Retention1Year {
			t.Errorf("retention = %q, %v; want the default %q", got, err, Retention1Year)
		}
		for _, choice := range Retentions {
			if err := tx.SetRetention(choice); err != nil {
				return err
			}
			if got, err := tx.Retention(); err != nil || got != choice {
				t.Errorf("retention after setting %q = %q, %v", choice, got, err)
			}
		}
		if err := tx.SetRetention("for a while"); err == nil {
			t.Error("an unknown retention was stored")
		}
		if got, _ := tx.Retention(); got != RetentionForever {
			t.Errorf("retention after a refused change = %q, want the last good one", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRetentionCutoff(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for retention, want := range map[Retention]time.Time{
		Retention90Days: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC),
		Retention1Year:  time.Date(2025, 12, 30, 12, 0, 0, 0, time.UTC),
		Retention2Years: time.Date(2024, 12, 30, 12, 0, 0, 0, time.UTC),
	} {
		if got, ok := retention.Cutoff(now); !ok || !got.Equal(want) {
			t.Errorf("%s: cutoff %v, %v; want %v", retention, got, ok, want)
		}
	}
	if _, ok := RetentionForever.Cutoff(now); ok {
		t.Error("forever has a cutoff")
	}
}

// historyRows is everything PruneHistory touches, as plain values, for whole-table comparisons.
type historyRows struct {
	Usage, Hours, Extra, Grants, Requests [][]any
}

func readHistory(t *testing.T, tx *Tx) historyRows {
	t.Helper()
	read := func(query string) [][]any {
		rows, err := tx.tx.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var result [][]any
		for rows.Next() {
			row := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range row {
				pointers[i] = &row[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			result = append(result, row)
		}
		return result
	}
	return historyRows{
		Usage:    read("SELECT login_id, budget_day, minutes FROM usage ORDER BY login_id, budget_day"),
		Hours:    read("SELECT login_id, budget_day, hour, minutes FROM hour_usage ORDER BY login_id, budget_day, hour"),
		Extra:    read("SELECT child_id, budget_day, minutes FROM extra_minutes ORDER BY child_id, budget_day"),
		Grants:   read("SELECT child_id, until FROM grant_history ORDER BY child_id, until"),
		Requests: read("SELECT child_id, id FROM requests ORDER BY child_id, id"),
	}
}

func TestPruneHistoryDeletesOnlyOlderRowsOfTheChild(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		ben, err := tx.AddChild("Ben")
		if err != nil {
			return err
		}
		if _, _, err := tx.AddComputer("desk"); err != nil {
			return err
		}
		annaLogin, err := tx.LinkLogin("Anna", "desk", 1000, nil)
		if err != nil {
			return err
		}
		benLogin, err := tx.LinkLogin("Ben", "desk", 1001, nil)
		if err != nil {
			return err
		}
		for _, login := range []Login{annaLogin, benLogin} {
			for _, day := range []string{"2026-12-08", "2026-12-09", "2026-12-10", "2026-12-11"} {
				if err := tx.RecordReport(login.ID, day, 5, 1, false, before); err != nil {
					return err
				}
				if err := tx.RecordHours(login.ID, day, map[int]int{9: 5}); err != nil {
					return err
				}
			}
		}
		for _, child := range []Child{anna, ben} {
			for _, day := range []string{"2026-12-09", "2026-12-10"} {
				if err := tx.AddExtraMinutes(child.ID, day, 15); err != nil {
					return err
				}
			}
			// Ends one second before, exactly at, and after the cutoff.
			for _, until := range []time.Time{before.Add(-time.Second), before, before.Add(time.Second)} {
				if err := tx.SetGrant(child.ID, rules.Grant{Until: until}, until.Add(-time.Minute), ""); err != nil {
					return err
				}
			}
			for _, made := range []struct {
				id string
				at time.Time
			}{{"old", before.Add(-time.Millisecond)}, {"edge", before}, {"new", before.Add(time.Millisecond)}} {
				if _, err := tx.OfferRequest(child.ID, TimeRequest{ID: made.id, SpanMinutes: 15, Made: made.at}, before.Add(time.Hour)); err != nil {
					return err
				}
			}
		}

		if err := tx.PruneHistory(anna.ID, "2026-12-10", before, before.Add(time.Hour)); err != nil {
			return err
		}

		got := readHistory(t, tx)
		a, b := annaLogin.ID, benLogin.ID
		want := historyRows{
			Usage: [][]any{
				{a, "2026-12-10", int64(5)},
				{a, "2026-12-11", int64(5)},
				{b, "2026-12-08", int64(5)},
				{b, "2026-12-09", int64(5)},
				{b, "2026-12-10", int64(5)},
				{b, "2026-12-11", int64(5)},
			},
			Hours: [][]any{
				{a, "2026-12-10", int64(9), int64(5)},
				{a, "2026-12-11", int64(9), int64(5)},
				{b, "2026-12-08", int64(9), int64(5)},
				{b, "2026-12-09", int64(9), int64(5)},
				{b, "2026-12-10", int64(9), int64(5)},
				{b, "2026-12-11", int64(9), int64(5)},
			},
			Extra: [][]any{
				{anna.ID, "2026-12-10", int64(15)},
				{ben.ID, "2026-12-09", int64(15)},
				{ben.ID, "2026-12-10", int64(15)},
			},
			Grants: [][]any{
				{anna.ID, before.Unix()},
				{anna.ID, before.Unix() + 1},
				{ben.ID, before.Unix() - 1},
				{ben.ID, before.Unix()},
				{ben.ID, before.Unix() + 1},
			},
			Requests: [][]any{
				{anna.ID, "edge"},
				{anna.ID, "new"},
				{ben.ID, "edge"},
				{ben.ID, "new"},
				{ben.ID, "old"},
			},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("history after pruning Anna (-want +got):\n%s", diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPruneHistoryKeepsTheRequestsStillInUse(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	before := now.Add(-time.Hour) // everything below was made earlier
	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		ben, err := tx.AddChild("Ben")
		if err != nil {
			return err
		}
		offer := func(child Child, id string, made time.Duration, state RequestState, answered time.Duration) {
			t.Helper()
			if _, err := tx.OfferRequest(child.ID, TimeRequest{ID: id, SpanMinutes: 15, Made: now.Add(-made)}, now); err != nil {
				t.Fatal(err)
			}
			if state != RequestPending {
				if ok, err := tx.AnswerRequest(child.ID, id, state, 15, now.Add(-answered)); err != nil || !ok {
					t.Fatalf("answer %s: %v, %v", id, ok, err)
				}
			}
		}
		day := 24 * time.Hour
		// Anna, oldest first: answered long ago, answered 12 hours ago, pending for three days.
		offer(anna, "answered long ago", 10*day, RequestDenied, 9*day)
		offer(anna, "answered 12 h ago", 5*day, RequestApproved, 12*time.Hour)
		offer(anna, "pending, replaced", 4*day, RequestPending, 0)
		offer(anna, "pending 3 days", 3*day, RequestPending, 0)
		// Ben's newest request was answered long ago, so Request no longer returns it.
		offer(ben, "ben answered long ago", 10*day, RequestDenied, 9*day)

		for _, child := range []Child{anna, ben} {
			if err := tx.PruneHistory(child.ID, "2026-12-29", before, now); err != nil {
				return err
			}
		}

		got := readHistory(t, tx).Requests
		want := [][]any{{anna.ID, "answered 12 h ago"}, {anna.ID, "pending 3 days"}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("requests after pruning (-want +got):\n%s", diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
