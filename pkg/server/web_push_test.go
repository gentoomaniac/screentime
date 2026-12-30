package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/store"
)

const chromeOnAndroid = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"

// subscription is the form push.js posts.
func subscription(t testing.TB, endpoint string) url.Values {
	t.Helper()
	device := newTestDevice(t)
	return url.Values{"endpoint": {endpoint}, "p256dh": {device.p256dh()}, "auth": {device.authSecret()}}
}

func (e *webEnv) subscribe(form url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	form.Set("csrf", e.csrf)
	return e.serve(request{method: http.MethodPost, path: "/push/subscribe", form: form, header: map[string]string{"User-Agent": chromeOnAndroid}})
}

func TestSubscribeStoresTheDeviceAndRenewsIt(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	form := subscription(t, "https://push.example/abc")

	if rec := e.subscribe(form); rec.Code != http.StatusNoContent {
		t.Fatalf("subscribe = %d: %s", rec.Code, rec.Body)
	}
	subs := e.pushSubscriptions()
	if len(subs) != 1 || subs[0].Name != "Chrome on Android" || !subs[0].Added.Equal(e.now) || !subs[0].Wants(store.PushKindRequests) {
		t.Fatalf("stored = %+v, want one Chrome on Android that wants requests", subs)
	}

	// The browser renews its keys: same endpoint, no second device.
	renewal := subscription(t, "https://push.example/abc")
	if rec := e.subscribe(renewal); rec.Code != http.StatusNoContent {
		t.Fatalf("renew = %d: %s", rec.Code, rec.Body)
	}
	subs = e.pushSubscriptions()
	if len(subs) != 1 || subs[0].P256dh != renewal.Get("p256dh") || subs[0].Auth != renewal.Get("auth") {
		t.Errorf("after renewal = %+v, want the new keys on the one device", subs)
	}
}

func TestSubscribeNeedsTheLoginAndTheCSRFToken(t *testing.T) {
	e := newWebEnv(t)
	form := subscription(t, "https://push.example/abc")
	before := e.dump()

	wantRedirect(t, e.serve(request{method: http.MethodPost, path: "/push/subscribe", form: form}), "/login")

	e.logIn()
	if rec := e.serve(request{method: http.MethodPost, path: "/push/subscribe", form: form}); rec.Code != http.StatusForbidden {
		t.Errorf("without a token = %d, want 403", rec.Code)
	}
	form.Set("csrf", "wrong")
	if rec := e.serve(request{method: http.MethodPost, path: "/push/subscribe", form: form}); rec.Code != http.StatusForbidden {
		t.Errorf("with a wrong token = %d, want 403", rec.Code)
	}
	form.Set("csrf", e.csrf)
	rec := e.serve(request{method: http.MethodPost, path: "/push/subscribe", form: form, header: map[string]string{"Origin": "https://evil.example"}})
	if rec.Code != http.StatusForbidden {
		t.Errorf("from another origin = %d, want 403", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestSubscribeRefusesWhatIsNoSubscription(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	before := e.dump()
	valid := subscription(t, "https://push.example/abc")
	with := func(field, value string) url.Values {
		form := url.Values{"endpoint": valid["endpoint"], "p256dh": valid["p256dh"], "auth": valid["auth"]}
		form.Set(field, value)
		return form
	}
	for name, form := range map[string]url.Values{
		"http endpoint":      with("endpoint", "http://push.example/abc"),
		"other scheme":       with("endpoint", "ftp://push.example/abc"),
		"no scheme":          with("endpoint", "push.example/abc"),
		"no host":            with("endpoint", "https:///abc"),
		"loopback":           with("endpoint", "https://127.0.0.1/abc"),
		"private":            with("endpoint", "https://10.1.2.3:8443/abc"),
		"private v6":         with("endpoint", "https://[fd00::1]/abc"),
		"CGNAT":              with("endpoint", "https://100.64.0.9/abc"),
		"empty endpoint":     with("endpoint", ""),
		"endpoint too long":  with("endpoint", "https://push.example/"+strings.Repeat("a", maxEndpointBytes)),
		"short p256dh":       with("p256dh", "AAAA"),
		"p256dh not base64":  with("p256dh", "!!!"),
		"empty auth":         with("auth", ""),
		"auth of wrong size": with("auth", valid.Get("p256dh")),
	} {
		if rec := e.subscribe(form); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400: %s", name, rec.Code, rec.Body)
		}
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}

	// Exactly the longest endpoint is fine.
	longest := "https://push.example/" + strings.Repeat("a", maxEndpointBytes-len("https://push.example/"))
	if rec := e.subscribe(with("endpoint", longest)); rec.Code != http.StatusNoContent {
		t.Errorf("an endpoint of %d bytes = %d, want 204: %s", len(longest), rec.Code, rec.Body)
	}
}

func TestSubscribeStopsAtTheLimit(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	for i := range maxPushSubscriptions {
		if rec := e.subscribe(subscription(t, "https://push.example/"+strconv.Itoa(i))); rec.Code != http.StatusNoContent {
			t.Fatalf("device %d = %d: %s", i, rec.Code, rec.Body)
		}
	}
	if rec := e.subscribe(subscription(t, "https://push.example/one-too-many")); rec.Code != http.StatusConflict {
		t.Errorf("one too many = %d, want 409", rec.Code)
	}
	if rec := e.subscribe(subscription(t, "https://push.example/0")); rec.Code != http.StatusNoContent {
		t.Errorf("a device renewing at the limit = %d, want 204", rec.Code)
	}
	if got := len(e.pushSubscriptions()); got != maxPushSubscriptions {
		t.Errorf("%d devices, want %d", got, maxPushSubscriptions)
	}
}

func TestSettingsListsTheDevicesAndGivesPushJsWhatItNeeds(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	service := newPushService(t)

	page := e.get("/settings").Body.String()
	for _, want := range []string{`data-vapid-key="` + e.pusher.PublicKey() + `"`, `<meta name="csrf" content="` + e.csrf + `">`, `src="/static/push.js"`, "None yet."} {
		if !strings.Contains(page, want) {
			t.Errorf("settings page without devices lacks %q", want)
		}
	}
	if strings.Contains(page, "Send a test") {
		t.Error("a test button with no device to send to")
	}

	e.addDevice(service, "/phone", store.PushKindRequests)
	page = e.get("/settings").Body.String()
	for _, want := range []string{`value="/phone"`, "Added 2026-12-29 12:00", `name="kinds" value="requests" checked`, "Time requests", "Send a test"} {
		if !strings.Contains(page, want) {
			t.Errorf("settings page with a device lacks %q", want)
		}
	}
	if strings.Contains(page, service.URL) {
		t.Error("the endpoint is on the page")
	}
}

func TestPushJsIsServed(t *testing.T) {
	e := newWebEnv(t)
	rec := e.get("/static/push.js")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("push.js = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestEditingADevice(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	service := newPushService(t)
	_, sub := e.addDevice(service, "/phone", store.PushKindRequests)
	path := "/push/" + strconv.FormatInt(sub.ID, 10)

	wantRedirect(t, e.post(path, url.Values{"name": {"  Mum's phone "}}), "/settings?saved")
	got := e.pushSubscriptions()
	if got[0].Name != "Mum's phone" || got[0].Wants(store.PushKindRequests) {
		t.Errorf("after unchecking = %+v, want the new name and no kinds", got[0])
	}
	wantRedirect(t, e.post(path, url.Values{"name": {"Mum's phone"}, "kinds": {"requests"}}), "/settings?saved")
	if got := e.pushSubscriptions(); !got[0].Wants(store.PushKindRequests) {
		t.Errorf("after checking = %+v, want requests", got[0])
	}

	before := e.dump()
	for name, form := range map[string]url.Values{
		"no name":      {"name": {" "}},
		"long name":    {"name": {strings.Repeat("a", maxDeviceNameRune+1)}},
		"control char": {"name": {"a\x00b"}},
		"unknown kind": {"name": {"x"}, "kinds": {"nonsense"}},
	} {
		if rec := e.post(path, form); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, rec.Code)
		}
	}
	if rec := e.post("/push/999", url.Values{"name": {"x"}}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown device = %d, want 404", rec.Code)
	}
	if diff := cmp.Diff(before, e.dump()); diff != "" {
		t.Errorf("store changed (-before +after):\n%s", diff)
	}
}

func TestRemovingADevice(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	service := newPushService(t)
	_, phone := e.addDevice(service, "/phone", store.PushKindRequests)
	e.addDevice(service, "/tablet", store.PushKindRequests)

	wantRedirect(t, e.post("/push/"+strconv.FormatInt(phone.ID, 10)+"/remove", url.Values{}), "/settings?saved")
	if got := e.pushSubscriptions(); len(got) != 1 || got[0].Name != "/tablet" {
		t.Errorf("devices left = %+v, want the tablet", got)
	}
	if rec := e.post("/push/"+strconv.FormatInt(phone.ID, 10)+"/remove", url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("removing twice = %d, want 404", rec.Code)
	}
}

func TestTheTestButtonPushesToEveryDevice(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	service := newPushService(t)
	phone, _ := e.addDevice(service, "/phone", store.PushKindRequests)
	e.addDevice(service, "/muted")

	wantRedirect(t, e.post("/push/test", url.Values{}), "/settings?sent")
	got := service.received(e)
	if len(got) != 2 {
		t.Fatalf("%d pushes, want one per device", len(got))
	}
	for _, request := range got {
		if request.endpointPath == "/phone" && !strings.Contains(string(phone.decrypt(t, request.body)), `"url":"/settings"`) {
			t.Errorf("test push = %s", phone.decrypt(t, request.body))
		}
	}
	if !strings.Contains(e.get("/settings?sent").Body.String(), "Test sent") {
		t.Error("the settings page does not say the test was sent")
	}
}

func TestDeviceNameComesFromTheUserAgent(t *testing.T) {
	for userAgent, want := range map[string]string{
		chromeOnAndroid: "Chrome on Android",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1": "Safari on iPhone",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                                  "Firefox on Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0":           "Edge on Windows",
		"curl/8.0": "Unknown device",
		"":         "Unknown device",
	} {
		if got := deviceName(userAgent); got != want {
			t.Errorf("deviceName(%q) = %q, want %q", userAgent, got, want)
		}
	}
}
