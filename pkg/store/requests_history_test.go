package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestOfferedRequestsAreKeptByIdAndNeverComeBack(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.UnixMilli(1_800_000_000_000)
	a := TimeRequest{ID: "a", SpanMinutes: 30, Made: now.Add(-time.Minute)}
	b := TimeRequest{ID: "b", SpanMinutes: 60, Made: now.Add(-time.Second)}
	// Made in the future: cut to now once, on first receipt. Offered again later it must not be
	// cut anew and so become the newest.
	future := TimeRequest{ID: "f", SpanMinutes: 15, Made: now.Add(time.Hour)}

	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		offer := func(r TimeRequest, at time.Time) {
			t.Helper()
			if _, err := tx.OfferRequest(anna.ID, r, at); err != nil {
				t.Fatal(err)
			}
		}
		current := func() TimeRequest {
			t.Helper()
			got, _, err := tx.Request(anna.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}

		offer(a, now)
		offer(b, now)
		offer(a, now)
		if diff := cmp.Diff(TimeRequest{ID: "b", SpanMinutes: 60, Made: b.Made, State: RequestPending}, current()); diff != "" {
			t.Errorf("A, B, A again: current request (-want +got):\n%s", diff)
		}

		offer(future, now)
		if diff := cmp.Diff(TimeRequest{ID: "f", SpanMinutes: 15, Made: now, State: RequestPending}, current()); diff != "" {
			t.Errorf("a request from the future (-want +got):\n%s", diff)
		}
		offer(TimeRequest{ID: "g", SpanMinutes: 120, Made: now.Add(time.Second)}, now.Add(2*time.Second))
		offer(future, now.Add(2*time.Second))
		if got := current(); got.ID != "g" {
			t.Errorf("the future request offered again took over: current %+v, want g", got)
		}

		// A denied request offered again changes nothing.
		if ok, err := tx.AnswerRequest(anna.ID, "g", RequestDenied, 0, now); err != nil || !ok {
			t.Fatalf("deny: %v, %v", ok, err)
		}
		offer(TimeRequest{ID: "g", SpanMinutes: 120, Made: now.Add(time.Second)}, now.Add(3*time.Second))
		want := TimeRequest{ID: "g", SpanMinutes: 120, Made: now.Add(time.Second), State: RequestDenied, Answered: now}
		if diff := cmp.Diff(want, current()); diff != "" {
			t.Errorf("denied request offered again (-want +got):\n%s", diff)
		}

		// A request that is not the current one can't be answered.
		if ok, err := tx.AnswerRequest(anna.ID, "b", RequestApproved, 60, now); err != nil || ok {
			t.Errorf("answering an older request: %v, %v; want false", ok, err)
		}

		// Offering a request deletes nothing: the daily prune does that.
		later := now.Add(31 * 24 * time.Hour)
		offer(TimeRequest{ID: "h", SpanMinutes: 15, Made: later}, later)
		var rows int
		if err := tx.tx.QueryRow("SELECT COUNT(*) FROM requests").Scan(&rows); err != nil || rows != 5 {
			t.Errorf("%d rows after 31 days, %v; want all 5", rows, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOnlyTheRequestRequestPicksCanBeAnswered(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.UnixMilli(1_800_000_000_000)
	same := now.Add(-time.Second)

	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		for _, id := range []string{"first", "second"} {
			if _, err := tx.OfferRequest(anna.ID, TimeRequest{ID: id, SpanMinutes: 15, Made: same}, now); err != nil {
				return err
			}
		}
		// Equal times: the later row is the current one, as Request orders them.
		if ok, err := tx.AnswerRequest(anna.ID, "first", RequestDenied, 0, now); err != nil || ok {
			t.Errorf("answering the older of two equal times: %v, %v; want false", ok, err)
		}
		if ok, err := tx.AnswerRequest(anna.ID, "second", RequestDenied, 0, now); err != nil || !ok {
			t.Errorf("answering the current one: %v, %v; want true", ok, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestARequestOlderThanTheRetentionIsNotStored(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.UnixMilli(1_800_000_000_000)

	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		year := 365 * 24 * time.Hour
		old := TimeRequest{ID: "old", SpanMinutes: 15, Made: now.Add(-year - time.Millisecond)}
		if _, err := tx.OfferRequest(anna.ID, old, now); err != nil {
			return err
		}
		if _, found, err := tx.Request(anna.ID, now); err != nil || found {
			t.Errorf("a request older than the retention: found %v, %v; want none", found, err)
		}
		edge := TimeRequest{ID: "edge", SpanMinutes: 15, Made: now.Add(-year)}
		if _, err := tx.OfferRequest(anna.ID, edge, now); err != nil {
			return err
		}
		if got, found, err := tx.Request(anna.ID, now); err != nil || !found || got.ID != "edge" {
			t.Errorf("a request exactly as old as the retention: %+v, found %v, %v; want it kept", got, found, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
