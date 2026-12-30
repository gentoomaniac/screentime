package client

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxNoteRunes = 200

// RequestState is how far a request has come: asked and waiting, or answered by the parent.
type RequestState string

const (
	RequestPending  RequestState = "pending"
	RequestApproved RequestState = "approved"
	RequestDenied   RequestState = "denied"
)

// Request is the user's ask for more time, see design/applet.md. A user has at most one; a new
// one replaces it. It stays in the state file after the answer, so the applet can show it.
type Request struct {
	// ID is 128 random bits in hex, made by the client; the server tells requests apart by it.
	ID string `json:"id"`
	// SpanMinutes is how much time is asked for; 0 means the rest of the budget day.
	SpanMinutes int          `json:"span_minutes"`
	Note        string       `json:"note,omitempty"`
	Made        time.Time    `json:"made"`
	State       RequestState `json:"state"`
	// GrantedMinutes is the span the parent granted, 0 meaning the rest of the day; it only means
	// something once State is approved.
	GrantedMinutes int `json:"granted_minutes,omitempty"`
	// Notified is set once the user was told the answer, so it is told only once.
	Notified bool `json:"notified,omitempty"`
}

// requestSpans are the spans a request may ask for, by the word the socket protocol uses.
var requestSpans = map[string]int{"15": 15, "30": 30, "60": 60, "120": 120, "180": 180, "day": 0}

// newRequestID returns 128 random bits in hex.
func newRequestID() string {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		panic(err) // the kernel's random source failing is not recoverable
	}
	return hex.EncodeToString(id)
}

// parseRequestArguments reads "<span> <note>" from a socket request. The note may be empty.
func parseRequestArguments(arguments string) (spanMinutes int, note string, err error) {
	span, note, _ := strings.Cut(arguments, " ")
	spanMinutes, ok := requestSpans[span]
	if !ok {
		return 0, "", errors.New("span must be 15, 30, 60, 120, 180 or day")
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxNoteRunes {
		return 0, "", fmt.Errorf("note longer than %d characters", maxNoteRunes)
	}
	// IsPrint takes invalid UTF-8 for U+FFFD, which prints, so it is checked apart: protobuf
	// refuses to marshal such a string, and then no poll of the machine would go through.
	if !utf8.ValidString(note) || strings.ContainsFunc(note, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return 0, "", errors.New("note has characters that can't be shown")
	}
	return spanMinutes, note, nil
}

// spanText names a span of minutes for the user; 0 is the rest of the budget day. The server has
// its own copy, spanLabel in pkg/server/web_request.go: keep the wording of both in step.
func spanText(minutes int) string {
	switch {
	case minutes == 0:
		return "the rest of the day"
	case minutes < 60 || minutes%60 != 0:
		return fmt.Sprintf("%d min", minutes)
	case minutes == 60:
		return "1 hour"
	default:
		return fmt.Sprintf("%d hours", minutes/60)
	}
}

// outcomeMessage tells the user how the parent answered the request.
func (r Request) outcomeMessage() string {
	asked := spanText(r.SpanMinutes)
	switch {
	case r.State == RequestDenied:
		return fmt.Sprintf("Your request for %s was not approved", asked)
	case r.GrantedMinutes != r.SpanMinutes:
		return fmt.Sprintf("Your request for %s was approved for %s", asked, spanText(r.GrantedMinutes))
	default:
		return fmt.Sprintf("Your request for %s was approved", asked)
	}
}
