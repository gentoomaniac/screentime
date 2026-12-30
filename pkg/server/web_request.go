package server

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/gentoomaniac/screentime/pkg/store"
)

// requestView is a child's pending request for more time, as the overview and the child page
// show it, with the buttons to answer it.
type requestView struct {
	CSRF      string
	ChildID   int64
	ChildName string
	RequestID string
	// Span reads "1 hour", Made is when the child asked.
	Span string
	Note string
	Made string
	// Approving shows the grant form, with the asked span chosen, instead of the Approve button.
	Approving bool
	Spans     []spanChoice
}

// spanLabel names a span of minutes as the pages say it; 0 is the rest of the budget day. The
// client has its own copy, spanText in pkg/client/request.go: keep the wording of both in step.
func spanLabel(minutes int) string {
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

// spanButtonLabel names a span as the buttons and choices of the pages do.
func spanButtonLabel(minutes int) string {
	if minutes == 0 {
		return "Rest of the day"
	}
	return spanLabel(minutes)
}

// spanValue is what the grant form posts for a span of minutes.
func spanValue(minutes int) string {
	if minutes == 0 {
		return "day"
	}
	return strconv.Itoa(minutes)
}

// requestViewOf returns the child's request if it is waiting for an answer, else nil.
func (w *Web) requestViewOf(tx *store.Tx, child store.Child, csrf string) (*requestView, error) {
	request, found, err := tx.Request(child.ID, w.now())
	if err != nil || !found || request.State != store.RequestPending {
		return nil, err
	}
	view := &requestView{
		CSRF:      csrf,
		ChildID:   child.ID,
		ChildName: child.Name,
		RequestID: request.ID,
		Span:      spanLabel(request.SpanMinutes),
		Note:      request.Note,
		Made:      request.Made.In(w.location).Format("Mon 15:04"),
	}
	for _, minutes := range requestSpans {
		view.Spans = append(view.Spans, spanChoice{Value: spanValue(minutes), Label: spanLabel(minutes), Chosen: minutes == request.SpanMinutes})
	}
	return view, nil
}

func (w *Web) denyRequest(rw http.ResponseWriter, r *http.Request, csrf string) {
	w.changeChild(rw, r, csrf, func(tx *store.Tx, child *store.Child, data *childPage) ([]string, error) {
		denied, err := tx.AnswerRequest(child.ID, r.PostFormValue("request"), store.RequestDenied, 0, w.now())
		if err != nil {
			return nil, err
		}
		if denied {
			data.Done = fmt.Sprintf("Denied %s's request", child.Name)
			return nil, nil
		}
		return []string{"Deny: the request was answered or replaced already"}, nil
	})
}
