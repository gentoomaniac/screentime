package server

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gentoomaniac/screentime/pkg/store"
)

const (
	maxPushSubscriptions = 20
	// maxEndpointBytes is generous: the push services' endpoints are a few hundred bytes.
	maxEndpointBytes  = 1024
	maxDeviceNameRune = 60
	// A Web Push subscription's keys: an uncompressed P-256 point and a 16 byte secret.
	p256dhBytes = 65
	authBytes   = 16
)

var pushKindLabels = map[store.PushKind]string{
	store.PushKindRequests: "Time requests",
}

type pushDevice struct {
	ID    int64
	Name  string
	Added string
	Kinds []pushKindChoice
}

type pushKindChoice struct {
	Value, Label string
	Chosen       bool
}

// pushPage is the settings page's part about notifications.
type pushPage struct {
	// VAPIDKey is what push.js subscribes with.
	VAPIDKey string
	Devices  []pushDevice
	Sent     bool
}

func (w *Web) pushPage(tx *store.Tx, r *http.Request) (pushPage, error) {
	subs, err := tx.PushSubscriptions()
	if err != nil {
		return pushPage{}, err
	}
	data := pushPage{VAPIDKey: w.pusher.PublicKey(), Sent: r.URL.Query().Has("sent")}
	for _, sub := range subs {
		device := pushDevice{ID: sub.ID, Name: sub.Name, Added: sub.Added.In(w.location).Format("2006-01-02 15:04")}
		for _, kind := range store.PushKinds {
			device.Kinds = append(device.Kinds, pushKindChoice{Value: string(kind), Label: pushKindLabels[kind], Chosen: sub.Wants(kind)})
		}
		data.Devices = append(data.Devices, device)
	}
	return data, nil
}

// subscribePush stores the subscription push.js made. It answers with plain text errors, which
// the script shows.
func (w *Web) subscribePush(rw http.ResponseWriter, r *http.Request, _ string) {
	endpoint, p256dh, auth := r.PostFormValue("endpoint"), r.PostFormValue("p256dh"), r.PostFormValue("auth")
	if err := validateSubscription(endpoint, p256dh, auth); err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	sub := store.PushSubscription{Endpoint: endpoint, P256dh: p256dh, Auth: auth, Name: deviceName(r.UserAgent()), Added: w.now()}
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error { return tx.AddPushSubscription(sub, maxPushSubscriptions) })
	if errors.Is(err, store.ErrTooManyPushSubscriptions) {
		http.Error(rw, "Too many devices: remove one first.", http.StatusConflict)
		return
	}
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

func validateSubscription(endpoint, p256dh, auth string) error {
	parsed, err := url.Parse(endpoint)
	switch {
	case len(endpoint) > maxEndpointBytes:
		return errors.New("the endpoint is too long")
	case err != nil || parsed.Scheme != "https" || parsed.Host == "":
		return errors.New("the endpoint must be an https address")
	case isInternalLiteral(parsed.Hostname()):
		return errors.New("the endpoint must not be an internal address")
	case !isKey(p256dh, p256dhBytes):
		return errors.New("the p256dh key is not valid")
	case !isKey(auth, authBytes):
		return errors.New("the auth secret is not valid")
	}
	return nil
}

// isInternalLiteral says whether host is an IP address that a push service never has. Names are
// checked when the push connects.
func isInternalLiteral(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && isInternalAddress(addr)
}

// isKey says whether s is base64url, as the browser encodes the keys, of length bytes.
func isKey(s string, length int) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(decoded) == length
}

// deviceNames are the words looked for in a User-Agent, the first match counting: Edge,
// Chrome and Safari all say "Safari", Android says "Linux".
var (
	browserNames = [][2]string{{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}}
	systemNames  = [][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"}, {"Macintosh", "Mac"}, {"Linux", "Linux"}}
)

// deviceName guesses a name like "Chrome on Android" for a device from its User-Agent; the
// parent can change it.
func deviceName(userAgent string) string {
	find := func(names [][2]string) string {
		for _, name := range names {
			if strings.Contains(userAgent, name[0]) {
				return name[1]
			}
		}
		return ""
	}
	browser, system := find(browserNames), find(systemNames)
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser != "" || system != "":
		return browser + system
	}
	return "Unknown device"
}

// editPushDevice renames a device and sets what it is told about.
func (w *Web) editPushDevice(rw http.ResponseWriter, r *http.Request, _ string) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || utf8.RuneCountInString(name) > maxDeviceNameRune || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		http.Error(rw, "the name must be 1 to 60 printable characters", http.StatusBadRequest)
		return
	}
	var kinds []store.PushKind
	for _, value := range r.PostForm["kinds"] {
		kind := store.PushKind(value)
		if !slices.Contains(store.PushKinds, kind) {
			http.Error(rw, "unknown kind of notification", http.StatusBadRequest)
			return
		}
		kinds = append(kinds, kind)
	}
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error { return tx.UpdatePushSubscription(id, name, kinds) })
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.redirectWithFlash(rw, r, "/settings", "Saved the notification settings of "+name)
}

func (w *Web) removePushDevice(rw http.ResponseWriter, r *http.Request, _ string) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	if err := w.store.InTx(r.Context(), func(tx *store.Tx) error { return tx.RemovePushSubscription(id) }); err != nil {
		w.fail(rw, r, err)
		return
	}
	w.redirectWithFlash(rw, r, "/settings", "Removed the device from the notifications")
}

func (w *Web) testPush(rw http.ResponseWriter, r *http.Request, _ string) {
	w.pusher.NotifyAll(PushMessage{
		Title: "Screen Time",
		Body:  "A test notification, sent " + w.now().In(w.location).Format(time.TimeOnly),
		Tag:   "test",
		URL:   "/settings",
	})
	w.redirectWithFlash(rw, r, "/settings", "Test sent to every device; it can take a few seconds to arrive")
}
