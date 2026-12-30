package server

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// pollEnv is a web page env with Anna's desktop linked and a phone that wants requests.
type pollEnv struct {
	*webEnv
	token   string
	service *pushService
	phone   *testDevice
}

func newPollEnv(t testing.TB) *pollEnv {
	e := newWebEnv(t)
	_, token := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	service := newPushService(t)
	phone, _ := e.addDevice(service, "/phone", store.PushKindRequests)
	e.addDevice(service, "/muted") // a device that wants no request
	return &pollEnv{webEnv: e, token: token, service: service, phone: phone}
}

// pushes is the messages the phone has been sent since the last call.
func (e *pollEnv) pushes() []PushMessage {
	e.t.Helper()
	var messages []PushMessage
	for _, request := range e.service.received(e.webEnv) {
		if request.endpointPath != "/phone" {
			e.t.Errorf("a push went to %s", request.endpointPath)
			continue
		}
		var message PushMessage
		if err := json.Unmarshal(e.phone.decrypt(e.t, request.body), &message); err != nil {
			e.t.Fatal(err)
		}
		messages = append(messages, message)
	}
	return messages
}

func TestANewRequestPushesToTheDevicesThatWantIt(t *testing.T) {
	e := newPollEnv(t)

	e.pollAs(e.token, requestReport(1000, "a", 60, "homework", e.now.Add(-time.Minute)))
	want := []PushMessage{{
		Title: "Anna asks for 1 hour",
		Body:  "homework",
		Tag:   fmt.Sprintf("request-%d-a", e.anna.ID),
		URL:   fmt.Sprintf("/children/%d?approve=a", e.anna.ID),
	}}
	if diff := cmp.Diff(want, e.pushes()); diff != "" {
		t.Errorf("pushes (-want +got):\n%s", diff)
	}

	// The same request reported again, by this or another computer, is not new.
	e.pollAs(e.token, requestReport(1000, "a", 60, "homework", e.now.Add(-time.Minute)))
	if got := e.pushes(); len(got) != 0 {
		t.Errorf("a repeated report pushed %+v", got)
	}

	// A newer one is.
	e.pollAs(e.token, requestReport(1000, "b&c", 0, "", e.now))
	got := e.pushes()
	if len(got) != 1 || got[0].Title != "Anna asks for the rest of the day" || got[0].URL != fmt.Sprintf("/children/%d?approve=b%%26c", e.anna.ID) {
		t.Errorf("pushes = %+v, want one for the rest of the day with the id escaped", got)
	}

	// The replaced one reported again is ignored by the store, so it is not pushed.
	e.pollAs(e.token, requestReport(1000, "a", 60, "homework", e.now.Add(-time.Minute)))
	if got := e.pushes(); len(got) != 0 {
		t.Errorf("a replaced request pushed %+v", got)
	}
}

func TestPollWithoutANewRequestPushesNothing(t *testing.T) {
	e := newPollEnv(t)
	e.pollAs(e.token, report(1000, "2026-12-29", 5))
	if got := e.pushes(); len(got) != 0 {
		t.Errorf("pushes = %+v, want none", got)
	}
}

func TestAPollThatFailsPushesNothing(t *testing.T) {
	e := newPollEnv(t)
	e.link("Anna", "desktop", 1001, nil)
	before := e.dump()

	// The request is stored, then the second report fails the whole Poll, so it is rolled back.
	bad := &screentimev1.LoginReport{Uid: 1001, BudgetDay: "not a day"}
	if _, err := e.pollAsError(e.token, requestReport(1000, "a", 60, "", e.now), bad); err == nil {
		t.Fatal("the poll with a bad report succeeded")
	}
	if got := e.pushes(); len(got) != 0 {
		t.Errorf("a rolled back request pushed %+v", got)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("the request was stored (-before +after):\n%s", diff)
	}
}

func TestASlowPushServiceDoesNotHoldUpPoll(t *testing.T) {
	e := newPollEnv(t)
	e.service.hang = true

	started := time.Now()
	e.pollAs(e.token, requestReport(1000, "a", 60, "", e.now))
	if took := time.Since(started); took > time.Second {
		t.Errorf("Poll took %v while the push service hung", took)
	}
	e.service.unblock()
	if got := e.pushes(); len(got) != 1 {
		t.Errorf("pushes = %+v, want the one that was waiting", got)
	}
}
