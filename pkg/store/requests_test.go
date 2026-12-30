package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestRequestsLifecycle(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.UnixMilli(1_800_000_000_000)
	first := TimeRequest{ID: "a", SpanMinutes: 60, Note: "homework", Made: now.Add(-time.Minute)}
	second := TimeRequest{ID: "b", SpanMinutes: 0, Note: "", Made: now.Add(-30 * time.Second)}

	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		ben, err := tx.AddChild("Ben")
		if err != nil {
			return err
		}
		pending := func(r TimeRequest) TimeRequest {
			r.State = RequestPending
			return r
		}
		steps := []struct {
			name       string
			do         func() (stored bool, err error)
			wantStored bool
			at         time.Time
			want       TimeRequest
			wantFound  bool
		}{
			{"none yet", func() (bool, error) { return false, nil }, false, now, TimeRequest{}, false},
			{"offered", func() (bool, error) { return tx.OfferRequest(anna.ID, first, now) }, true, now, pending(first), true},
			{"the same one again changes nothing", func() (bool, error) { return tx.OfferRequest(anna.ID, first, now) }, false, now, pending(first), true},
			{"a newer one replaces it", func() (bool, error) { return tx.OfferRequest(anna.ID, second, now) }, true, now, pending(second), true},
			{"the replaced one reported again is ignored", func() (bool, error) { return tx.OfferRequest(anna.ID, first, now) }, false, now, pending(second), true},
			{"a request from the future is taken as made now", func() (bool, error) {
				return tx.OfferRequest(anna.ID, TimeRequest{ID: "c", SpanMinutes: 15, Made: now.Add(time.Hour)}, now)
			}, true, now, pending(TimeRequest{ID: "c", SpanMinutes: 15, Made: now}), true},
		}
		for _, step := range steps {
			stored, err := step.do()
			if err != nil {
				t.Errorf("%s: %v", step.name, err)
				continue
			}
			if stored != step.wantStored {
				t.Errorf("%s: stored = %v, want %v", step.name, stored, step.wantStored)
			}
			got, found, err := tx.Request(anna.ID, step.at)
			if err != nil {
				return err
			}
			if found != step.wantFound {
				t.Errorf("%s: found = %v, want %v", step.name, found, step.wantFound)
			}
			if diff := cmp.Diff(step.want, got); diff != "" {
				t.Errorf("%s: request (-want +got):\n%s", step.name, diff)
			}
		}

		if _, found, err := tx.Request(ben.ID, now); err != nil || found {
			t.Errorf("another child's request: found %v, %v; want none", found, err)
		}

		// Answering.
		answeredAt := now.Add(time.Minute)
		ok, err := tx.AnswerRequest(anna.ID, "b", RequestApproved, 30, answeredAt)
		if err != nil || ok {
			t.Errorf("answering a replaced request: %v, %v; want false", ok, err)
		}
		if ok, err = tx.AnswerRequest(anna.ID, "c", RequestApproved, 30, answeredAt); err != nil || !ok {
			t.Errorf("answering the current request: %v, %v; want true", ok, err)
		}
		if ok, err = tx.AnswerRequest(anna.ID, "c", RequestDenied, 0, answeredAt); err != nil || ok {
			t.Errorf("answering twice: %v, %v; want false", ok, err)
		}
		want := TimeRequest{ID: "c", SpanMinutes: 15, Made: now, State: RequestApproved, GrantedMinutes: 30, Answered: answeredAt}
		got, _, err := tx.Request(anna.ID, answeredAt)
		if err != nil {
			return err
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("answered request (-want +got):\n%s", diff)
		}

		// An answered request is still there for a day, then gone.
		if _, found, _ := tx.Request(anna.ID, answeredAt.Add(24*time.Hour-time.Millisecond)); !found {
			t.Error("answered request gone before a day has passed")
		}
		if _, found, _ := tx.Request(anna.ID, answeredAt.Add(24*time.Hour)); found {
			t.Error("answered request still there after a day")
		}

		// A new request replaces an answered one and is pending again.
		fresh := TimeRequest{ID: "d", SpanMinutes: 120, Made: now.Add(time.Second)}
		if _, err := tx.OfferRequest(anna.ID, fresh, now.Add(time.Minute)); err != nil {
			return err
		}
		got, _, err = tx.Request(anna.ID, now.Add(time.Minute))
		if err != nil {
			return err
		}
		if diff := cmp.Diff(pending(fresh), got); diff != "" {
			t.Errorf("request after an answered one (-want +got):\n%s", diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
