package server

import (
	"net/http"

	"github.com/gentoomaniac/screentime/pkg/store"
)

// reviewPage is the page a push notification opens: one request of a child, ready to be answered.
type reviewPage struct {
	page
	ChildID   int64
	ChildName string
	// Request is the request to review. It is nil if the request changed since the link was made;
	// Current is then the one waiting now, if any.
	Request *requestView
	Current *requestView
	// Left is the child's minutes left on the shared budget today.
	Left int
	// Grant carries the form with the asked span chosen, and the unlock a new one would replace.
	Grant grantControls
}

// showReview shows the review of the child's request requestID, or says that it changed.
func (w *Web) showReview(rw http.ResponseWriter, r *http.Request, csrf string, childID int64, requestID string) {
	var data reviewPage
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		child, err := tx.ChildByID(childID)
		if err != nil {
			return err
		}
		input, status, err := budgetStatus(tx, child, store.Login{ChildID: child.ID}, w.location, w.now())
		if err != nil {
			return err
		}
		pending, err := w.requestViewOf(tx, child, csrf)
		if err != nil {
			return err
		}
		data = reviewPage{
			page:      w.loggedInPage(r, "overview", "Review request", csrf),
			ChildID:   child.ID,
			ChildName: child.Name,
			Left:      status.MinutesLeft,
		}
		chosenMinutes := unlockMinutes
		if pending != nil && pending.RequestID == requestID {
			data.Request = pending
			chosenMinutes = pending.SpanMinutes
		} else {
			data.Current = pending
		}
		data.Grant, err = w.grantControlsFor(tx, csrf, child, input, status, chosenMinutes)
		return err
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.render(rw, http.StatusOK, "review", data)
}
