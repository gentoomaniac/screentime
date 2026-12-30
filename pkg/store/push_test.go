package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestPushSubscriptions(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	added := time.Unix(1_800_000_000, 0)
	phone := PushSubscription{Endpoint: "https://push.example/phone", P256dh: "key1", Auth: "auth1", Name: "Phone", Added: added}
	laptop := PushSubscription{Endpoint: "https://push.example/laptop", P256dh: "key2", Auth: "auth2", Name: "Laptop", Added: added}

	err = s.InTx(context.Background(), func(tx *Tx) error {
		if err := tx.AddPushSubscription(phone, 2); err != nil {
			t.Fatal(err)
		}
		if err := tx.AddPushSubscription(laptop, 2); err != nil {
			t.Fatal(err)
		}
		got, err := tx.PushSubscriptions()
		if err != nil {
			t.Fatal(err)
		}
		phone.ID, phone.Kinds = got[0].ID, PushKinds
		laptop.ID, laptop.Kinds = got[1].ID, PushKinds
		if diff := cmp.Diff([]PushSubscription{phone, laptop}, got); diff != "" {
			t.Errorf("subscriptions (-want +got):\n%s", diff)
		}

		// The browser renewing its keys is no new device, whatever the limit, and keeps the choices.
		if err := tx.UpdatePushSubscription(phone.ID, "Anna's phone", nil); err != nil {
			t.Fatal(err)
		}
		if err := tx.AddPushSubscription(PushSubscription{Endpoint: phone.Endpoint, P256dh: "newkey", Auth: "newauth", Name: "ignored"}, 2); err != nil {
			t.Fatal(err)
		}
		got, err = tx.PushSubscriptions()
		if err != nil {
			t.Fatal(err)
		}
		phone.Name, phone.Kinds, phone.P256dh, phone.Auth = "Anna's phone", nil, "newkey", "newauth"
		if diff := cmp.Diff([]PushSubscription{phone, laptop}, got); diff != "" {
			t.Errorf("after renewing (-want +got):\n%s", diff)
		}
		if got[0].Wants(PushKindRequests) || !got[1].Wants(PushKindRequests) {
			t.Errorf("wants: phone %v, laptop %v", got[0].Wants(PushKindRequests), got[1].Wants(PushKindRequests))
		}

		err = tx.AddPushSubscription(PushSubscription{Endpoint: "https://push.example/third"}, 2)
		if !errors.Is(err, ErrTooManyPushSubscriptions) {
			t.Errorf("a third device = %v, want ErrTooManyPushSubscriptions", err)
		}

		if err := tx.UpdatePushSubscription(phone.ID, "x", []PushKind{"nonsense"}); err == nil {
			t.Error("an unknown kind was accepted")
		}
		if err := tx.UpdatePushSubscription(999, "x", nil); !errors.Is(err, ErrNotFound) {
			t.Errorf("updating an unknown device = %v, want ErrNotFound", err)
		}
		if err := tx.RemovePushSubscription(laptop.ID); err != nil {
			t.Fatal(err)
		}
		if err := tx.RemovePushSubscription(laptop.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("removing twice = %v, want ErrNotFound", err)
		}
		got, err = tx.PushSubscriptions()
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]PushSubscription{phone}, got); diff != "" {
			t.Errorf("after removing (-want +got):\n%s", diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
