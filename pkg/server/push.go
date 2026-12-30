package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/screentime/pkg/store"
)

const (
	// pushQueueSize bounds the notifications waiting to be sent; beyond it they are dropped, so
	// a stuck push service can never hold up the Poll that wants to send one.
	pushQueueSize = 16
	// pushTimeout is how long one push may take before it is given up.
	pushTimeout = 10 * time.Second
	// pushTTL is how long a push service keeps a notification for a device that is offline, in
	// seconds: a request that old has most likely been dealt with.
	pushTTL = 60 * 60
)

// PushMessage is what the service worker (static/sw.js) shows. It travels as the encrypted
// payload of the push, so the push service never sees it.
type PushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Tag lets a notification of the same thing replace the earlier one.
	Tag string `json:"tag"`
	// URL is opened on a tap; it is on this server.
	URL string `json:"url"`
}

type pushJob struct {
	kind    store.PushKind // empty for every device, whatever it chose
	message PushMessage
}

// Pusher sends Web Push notifications to the stored devices, one queued message at a time.
type Pusher struct {
	store   *store.Store
	keys    VAPIDKeys
	contact string
	client  *http.Client
	timeout time.Duration
	queue   chan pushJob
	// queued counts messages not yet sent, for tests to wait on.
	queued sync.WaitGroup
}

// NewPusher makes a pusher; Run starts it. contact is the address or https URL the push
// services may use to reach the operator, as VAPID asks.
func NewPusher(db *store.Store, keys VAPIDKeys, contact string) *Pusher {
	return &Pusher{
		store:   db,
		keys:    keys,
		contact: contact,
		client: &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{Control: refuseInternalAddress}).DialContext,
			},
			// A push service answers directly; a redirect would be an endpoint sending the server
			// somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		timeout: pushTimeout,
		queue:   make(chan pushJob, pushQueueSize),
	}
}

// carrierGradeNAT is 100.64.0.0/10, which netip's IsPrivate leaves out.
var carrierGradeNAT = netip.MustParsePrefix("100.64.0.0/10")

// isInternalAddress says whether addr is one a push service never has: loopback, private,
// link-local, unspecified, multicast or carrier-grade NAT.
func isInternalAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsMulticast() ||
		addr.IsUnspecified() || carrierGradeNAT.Contains(addr)
}

// refuseInternalAddress is the dialer's Control: it sees the address a name resolved to just
// before connecting, so a name that points inside, or changes its answer between a check and the
// connection, can't make the server post to a machine on the home network.
func refuseInternalAddress(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	if isInternalAddress(addr) {
		return errors.New("refusing to push to an internal address")
	}
	return nil
}

// PublicKey is what the browser subscribes with.
func (p *Pusher) PublicKey() string { return p.keys.Public }

// Notify queues a message for the devices that want the kind, and never waits: if the queue is
// full the message is dropped.
func (p *Pusher) Notify(kind store.PushKind, message PushMessage) {
	p.queued.Add(1)
	select {
	case p.queue <- pushJob{kind: kind, message: message}:
	default:
		p.queued.Done()
		log.Warn().Str("title", message.Title).Msg("push queue is full, notification dropped")
	}
}

// NotifyAll queues a message for every device, whatever kinds it chose.
func (p *Pusher) NotifyAll(message PushMessage) { p.Notify("", message) }

// Run sends the queued messages until ctx ends.
func (p *Pusher) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-p.queue:
			p.deliver(ctx, job)
			p.queued.Done()
		}
	}
}

// deliver sends the message to all its devices at once, so one slow push service delays only
// itself.
func (p *Pusher) deliver(ctx context.Context, job pushJob) {
	var devices []store.PushSubscription
	err := p.store.InTx(ctx, func(tx *store.Tx) (err error) {
		devices, err = tx.PushSubscriptions()
		return err
	})
	if err != nil {
		log.Warn().Err(err).Msg("read the push subscriptions")
		return
	}
	payload, err := json.Marshal(job.message)
	if err != nil {
		log.Warn().Err(err).Msg("encode the push message")
		return
	}
	var wg sync.WaitGroup
	for _, device := range devices {
		if job.kind != "" && !device.Wants(job.kind) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			// The library appends to the message it is given, so each send gets its own copy.
			p.send(ctx, device, slices.Clone(payload))
		}()
	}
	wg.Wait()
}

func (p *Pusher) send(ctx context.Context, device store.PushSubscription, payload []byte) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	response, err := webpush.SendNotificationWithContext(ctx, payload,
		&webpush.Subscription{Endpoint: device.Endpoint, Keys: webpush.Keys{Auth: device.Auth, P256dh: device.P256dh}},
		&webpush.Options{
			HTTPClient:      p.client,
			Subscriber:      p.contact,
			VAPIDPublicKey:  p.keys.Public,
			VAPIDPrivateKey: p.keys.Private,
			TTL:             pushTTL,
			Urgency:         webpush.UrgencyHigh,
		})
	// The endpoint is not logged: it is the address a stranger could send junk to.
	logged := log.With().Int64("device", device.ID).Str("name", device.Name).Logger()
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err // without the endpoint it carries
		}
		logged.Warn().Err(err).Msg("push failed")
		return
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))

	switch {
	case response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone:
		// The browser dropped the subscription (the user turned it off or reinstalled).
		err := p.store.InTx(ctx, func(tx *store.Tx) error { return tx.RemovePushSubscription(device.ID) })
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			logged.Warn().Err(err).Msg("remove an expired push subscription")
			return
		}
		logged.Info().Int("status", response.StatusCode).Msg("push subscription expired, removed")
	case response.StatusCode < 200 || response.StatusCode > 299:
		logged.Warn().Int("status", response.StatusCode).Msg("push service refused")
	}
}
