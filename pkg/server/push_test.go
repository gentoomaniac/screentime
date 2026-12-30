package server

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/store"
)

// testDevice is the browser's side of a subscription: it holds the private key and the secret
// the server's push is encrypted for.
type testDevice struct {
	private *ecdh.PrivateKey
	auth    []byte
}

func newTestDevice(t testing.TB) *testDevice {
	t.Helper()
	private, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, authBytes)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return &testDevice{private: private, auth: auth}
}

func (d *testDevice) p256dh() string {
	return base64.RawURLEncoding.EncodeToString(d.private.PublicKey().Bytes())
}
func (d *testDevice) authSecret() string { return base64.RawURLEncoding.EncodeToString(d.auth) }

// decrypt reads a push body as the browser does (RFC 8291, RFC 8188 with one record).
func (d *testDevice) decrypt(t testing.TB, body []byte) []byte {
	t.Helper()
	const headerFixed = 16 + 4 + 1 // salt, record size, key id length
	if len(body) < headerFixed {
		t.Fatalf("push body of %d bytes is too short", len(body))
	}
	salt := body[:16]
	keyIDLength := int(body[20])
	senderPublic, err := ecdh.P256().NewPublicKey(body[headerFixed : headerFixed+keyIDLength])
	if err != nil {
		t.Fatal(err)
	}
	ciphertext := body[headerFixed+keyIDLength:]

	secret, err := d.private.ECDH(senderPublic)
	if err != nil {
		t.Fatal(err)
	}
	info := "WebPush: info\x00" + string(d.private.PublicKey().Bytes()) + string(senderPublic.Bytes())
	ikm, err := hkdf.Key(sha256.New, secret, d.auth, info, 32)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	padded, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("the push does not decrypt: %v", err)
	}
	// The plaintext ends with a 0x02 delimiter and zero padding.
	end := len(padded)
	for end > 0 && padded[end-1] == 0 {
		end--
	}
	if end == 0 || padded[end-1] != 2 {
		t.Fatalf("no last-record delimiter in %x", padded)
	}
	return padded[:end-1]
}

// pushRequest is what the fake push service received.
type pushRequest struct {
	endpointPath string
	header       http.Header
	body         []byte
}

// pushService is a fake push service: it records what it gets and answers with status.
type pushService struct {
	*httptest.Server
	requests chan pushRequest
	status   int
	// hang makes a request wait until the client gives up or unblock is called.
	hang    bool
	release chan struct{}
	once    sync.Once
}

// unblock lets the hanging requests go.
func (s *pushService) unblock() { s.once.Do(func() { close(s.release) }) }

func newPushService(t testing.TB) *pushService {
	t.Helper()
	s := &pushService{requests: make(chan pushRequest, 16), status: http.StatusCreated, release: make(chan struct{})}
	s.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.requests <- pushRequest{endpointPath: r.URL.Path, header: r.Header, body: body}
		if s.hang {
			select {
			case <-r.Context().Done():
			case <-s.release:
			}
			return
		}
		rw.WriteHeader(s.status)
	}))
	t.Cleanup(s.Close)
	t.Cleanup(s.unblock) // runs before Close, which waits for the requests
	return s
}

// received is the requests so far, once the pusher has sent everything queued.
func (s *pushService) received(e *webEnv) []pushRequest {
	e.t.Helper()
	e.pusher.queued.Wait()
	var got []pushRequest
	for {
		select {
		case request := <-s.requests:
			got = append(got, request)
		default:
			return got
		}
	}
}

// addDevice stores a device whose endpoint is path on the fake service.
func (e *webEnv) addDevice(service *pushService, path string, kinds ...store.PushKind) (*testDevice, store.PushSubscription) {
	e.t.Helper()
	device := newTestDevice(e.t)
	sub := store.PushSubscription{Endpoint: service.URL + path, P256dh: device.p256dh(), Auth: device.authSecret(), Name: path, Added: e.now}
	e.inTx(func(tx *store.Tx) error {
		if err := tx.AddPushSubscription(sub, maxPushSubscriptions); err != nil {
			return err
		}
		subs, err := tx.PushSubscriptions()
		if err != nil {
			return err
		}
		sub = subs[len(subs)-1]
		return tx.UpdatePushSubscription(sub.ID, sub.Name, kinds)
	})
	return device, sub
}

func (e *webEnv) pushSubscriptions() []store.PushSubscription { return e.dump().PushSubscriptions }

var anAsk = PushMessage{Title: "Anna asks for 1 hour", Body: "homework", Tag: "request-1-a", URL: "/children/1?approve=a"}

func TestPushIsEncryptedAndSignedForTheEndpoint(t *testing.T) {
	e := newWebEnv(t)
	service := newPushService(t)
	device, _ := e.addDevice(service, "/phone", store.PushKindRequests)

	e.pusher.Notify(store.PushKindRequests, anAsk)
	got := service.received(e)
	if len(got) != 1 {
		t.Fatalf("%d pushes, want 1", len(got))
	}

	header := got[0].header
	for name, want := range map[string]string{"Content-Encoding": "aes128gcm", "Ttl": "3600", "Urgency": "high"} {
		if header.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, header.Get(name), want)
		}
	}
	var message PushMessage
	if err := json.Unmarshal(device.decrypt(t, got[0].body), &message); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(anAsk, message); diff != "" {
		t.Errorf("payload (-want +got):\n%s", diff)
	}
	if strings.Contains(string(got[0].body), "homework") {
		t.Error("the note is in the body as plain text")
	}
	checkVAPIDHeader(t, header.Get("Authorization"), e.pusher.keys, service.URL, "https://example.test/contact")
}

// checkVAPIDHeader verifies the "vapid t=<jwt>, k=<key>" header (RFC 8292) the way a push
// service would.
func checkVAPIDHeader(t testing.TB, header string, keys VAPIDKeys, wantAudience, wantSubject string) {
	t.Helper()
	token, key, found := strings.Cut(strings.TrimPrefix(header, "vapid t="), ", k=")
	if !found || key != keys.Public {
		t.Fatalf("Authorization = %q, want a vapid token with the server's key", header)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q is no JWT", token)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		t.Fatalf("signature: %v, %d bytes", err, len(signature))
	}
	publicBytes, err := base64.RawURLEncoding.DecodeString(keys.Public)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), publicBytes)
	if err != nil {
		t.Fatal(err)
	}
	der, err := asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])})
	if err != nil {
		t.Fatal(err)
	}
	signed := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.VerifyASN1(public, signed[:], der) {
		t.Error("the JWT signature does not verify with the server's public key")
	}

	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims struct {
		Audience string `json:"aud"`
		Subject  string `json:"sub"`
		Expires  int64  `json:"exp"`
	}
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Audience != wantAudience || claims.Subject != wantSubject {
		t.Errorf("claims aud %q, sub %q; want %q, %q", claims.Audience, claims.Subject, wantAudience, wantSubject)
	}
	if until := time.Until(time.Unix(claims.Expires, 0)); until <= 0 || until > 24*time.Hour {
		t.Errorf("the token expires in %v, want within 24 hours (RFC 8292)", until)
	}
}

func TestPushGoesToEveryDeviceThatWantsTheKind(t *testing.T) {
	e := newWebEnv(t)
	service := newPushService(t)
	e.addDevice(service, "/phone", store.PushKindRequests)
	e.addDevice(service, "/tablet", store.PushKindRequests)
	e.addDevice(service, "/muted") // wants no kind

	e.pusher.Notify(store.PushKindRequests, anAsk)
	var paths []string
	for _, request := range service.received(e) {
		paths = append(paths, request.endpointPath)
	}
	slices.Sort(paths)
	if diff := cmp.Diff([]string{"/phone", "/tablet"}, paths); diff != "" {
		t.Errorf("devices pushed to (-want +got):\n%s", diff)
	}

	// A test goes to all, whatever they chose.
	e.pusher.NotifyAll(anAsk)
	if got := service.received(e); len(got) != 3 {
		t.Errorf("a test reached %d devices, want 3", len(got))
	}
}

func TestPushRemovesADeviceTheServiceForgot(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		e := newWebEnv(t)
		e.expectServerError = true // the removal is logged
		service := newPushService(t)
		service.status = status
		e.addDevice(service, "/gone", store.PushKindRequests)

		e.pusher.Notify(store.PushKindRequests, anAsk)
		service.received(e)
		if subs := e.pushSubscriptions(); len(subs) != 0 {
			t.Errorf("status %d: devices left: %+v", status, subs)
		}
		if strings.Contains(e.logs.String(), `"level":"warn"`) || strings.Contains(e.logs.String(), service.URL) {
			t.Errorf("status %d: log = %s, want no warning and no endpoint", status, e.logs.String())
		}
	}
}

func TestPushLogsAFailureAndKeepsTheDevice(t *testing.T) {
	e := newWebEnv(t)
	e.expectServerError = true
	service := newPushService(t)
	service.status = http.StatusInternalServerError
	e.addDevice(service, "/phone", store.PushKindRequests)

	e.pusher.Notify(store.PushKindRequests, anAsk)
	service.received(e)
	if len(e.pushSubscriptions()) != 1 {
		t.Error("the device was removed after a server error")
	}
	if log := e.logs.String(); !strings.Contains(log, `"level":"warn"`) || !strings.Contains(log, `"status":500`) || strings.Contains(log, service.URL) {
		t.Errorf("log = %s, want a warning with the status and without the endpoint", log)
	}
}

func TestPushToASlowEndpointTimesOutWithoutHoldingTheCaller(t *testing.T) {
	e := newWebEnv(t)
	e.expectServerError = true
	e.pusher.timeout = 50 * time.Millisecond
	service := newPushService(t)
	service.hang = true
	e.addDevice(service, "/slow", store.PushKindRequests)

	started := time.Now()
	e.pusher.Notify(store.PushKindRequests, anAsk)
	if took := time.Since(started); took > 20*time.Millisecond {
		t.Errorf("Notify took %v, it must only queue", took)
	}
	service.received(e)
	if log := e.logs.String(); !strings.Contains(log, "push failed") || !strings.Contains(log, "deadline exceeded") {
		t.Errorf("log = %s, want the timeout", log)
	}
	if len(e.pushSubscriptions()) != 1 {
		t.Error("the device was removed after a timeout")
	}
}

func TestPushDropsMessagesWhenTheQueueIsFull(t *testing.T) {
	e := newWebEnv(t)
	e.expectServerError = true
	idle := NewPusher(e.store, e.pusher.keys, "https://example.test/contact") // never run
	for range pushQueueSize + 1 {
		idle.Notify(store.PushKindRequests, anAsk)
	}
	if len(idle.queue) != pushQueueSize || strings.Count(e.logs.String(), "push queue is full") != 1 {
		t.Errorf("queue holds %d, log = %s; want %d queued and one dropped", len(idle.queue), e.logs.String(), pushQueueSize)
	}
}

func TestPusherStopsWithItsContext(t *testing.T) {
	e := newWebEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.pusher.Run(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

func TestPushRefusesInternalAddresses(t *testing.T) {
	for address, refused := range map[string]bool{
		"127.0.0.1": true, "127.1.2.3": true, "::1": true, "10.0.0.1": true, "172.16.5.5": true, "172.31.255.255": true,
		"192.168.1.1": true, "fd12:3456::1": true, "169.254.169.254": true, "fe80::1": true, "0.0.0.0": true, "::": true,
		"224.0.0.1": true, "ff02::1": true, "100.64.0.1": true, "100.127.255.255": true, "::ffff:10.0.0.1": true,
		"8.8.8.8": false, "172.32.0.1": false, "100.128.0.1": false, "2a00:1450::1": false, "::ffff:8.8.8.8": false,
	} {
		err := refuseInternalAddress("tcp", net.JoinHostPort(address, "443"), nil)
		if (err != nil) != refused {
			t.Errorf("%s: refused = %v (%v), want %v", address, err != nil, err, refused)
		}
	}
}

func TestPushDialerRefusesLoopbackWhenItConnects(t *testing.T) {
	e := newWebEnv(t)
	e.expectServerError = true
	service := newPushService(t)
	e.addDevice(service, "/phone", store.PushKindRequests)
	guarded := NewPusher(e.store, e.pusher.keys, "https://example.test/contact") // the real dialer
	go guarded.Run(t.Context())

	guarded.Notify(store.PushKindRequests, anAsk)
	guarded.queued.Wait()
	if got := service.received(e); len(got) != 0 {
		t.Errorf("the push reached a loopback service: %+v", got)
	}
	if log := e.logs.String(); !strings.Contains(log, "internal address") {
		t.Errorf("log = %s, want the refusal", log)
	}
}
