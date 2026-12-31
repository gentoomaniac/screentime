package server

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/gentoomaniac/screentime/pkg/store"
)

// activityDays is how far back the Activity list of a computer reaches, and maxActivityShown how
// many of those entries it shows.
const (
	activityDays     = 7
	maxActivityShown = 200
)

// modeView is what the computer page says about the mode of a computer. It tells what the client
// confirmed, not what was asked for: "Armed" only once the client applies it.
type modeView struct {
	// Headline is what the computer does: Armed, Test mode, or that it has not checked in yet.
	Headline string
	// Pending says that the parents' last choice is not in force yet, or that the client ignores it.
	Pending string
	// Armed is what the parents chose; the button offers the other.
	Armed bool
}

// describeMode works out what to tell about the computer's mode from its choice and its client's
// last poll.
func describeMode(computer store.Computer) modeView {
	view := modeView{Armed: computer.Armed}
	polled := !computer.LastPoll.IsZero()
	switch {
	case !polled:
		view.Headline = "Not checked in yet"
		if computer.Armed {
			view.Pending = fmt.Sprintf("Arming requested; applies when %s first checks in.", computer.Name)
		}
	case computer.Applied == store.AppliedUnknown:
		// Only a client older than test mode leaves it out, and it always enforces.
		view.Headline = "Armed"
		if !computer.Armed {
			view.Pending = "This client is older than 0.4 and enforces anyway."
		}
	case computer.Applied == store.AppliedArmed:
		view.Headline = "Armed"
		if !computer.Armed {
			view.Pending = fmt.Sprintf("Back to test mode requested; applies when %s next checks in.", computer.Name)
		}
	default:
		view.Headline = "Test mode"
		if computer.Armed {
			view.Pending = fmt.Sprintf("Arming requested; applies when %s next checks in. A client started with --dry-run never applies it.", computer.Name)
		}
	}
	return view
}

// isInTestMode is whether the page tells the parents that nothing is locked on the computer: its
// client said it is in test mode, or it has not checked in yet and was not asked to enforce.
func isInTestMode(computer store.Computer) bool {
	return computer.Applied == store.AppliedTest || (computer.LastPoll.IsZero() && !computer.Armed)
}

// activityRow is one entry of the Activity list.
type activityRow struct {
	When string
	// Text says what was done or would have been, and to whom.
	Text string
}

// describeEvent writes an event for the parents: "Would lock Anna's session · time used up", or
// "Locked ..." for what really happened.
func describeEvent(event store.ComputerEvent, who string) string {
	possessive := who + "'s"
	pick := func(simulated, done string) string {
		if event.Simulated {
			return simulated
		}
		return done
	}
	var text string
	switch event.Kind {
	case store.ActionLock:
		text = pick("Would lock ", "Locked ") + possessive + " session"
	case store.ActionLogout:
		text = pick("Would log ", "Logged ") + who + " out"
	case store.ActionNotify:
		text = pick("Would show ", "Showed ") + who + " a notice"
	case store.ActionTerminal:
		text = pick("Would write to ", "Wrote to ") + possessive + " terminal"
	case store.ActionLoginDenied:
		text = pick("Would refuse ", "Refused ") + possessive + " login"
	case store.ActionEventsDropped:
		return fmt.Sprintf("%s events were lost: this computer could not reach the server for a long time", event.Text)
	default:
		return string(event.Kind)
	}
	if event.Text != "" {
		text += " · " + event.Text
	}
	return text
}

// activityOf lists the computer's last activityDays days, newest first, naming the child of each
// login; a uid nobody is linked to shows as "uid 1000".
func (w *Web) activityOf(tx *store.Tx, computer store.Computer) ([]activityRow, error) {
	events, err := tx.EventsSince(computer.ID, w.now().AddDate(0, 0, -activityDays))
	if err != nil {
		return nil, err
	}
	logins, err := tx.LoginsOfComputer(computer.ID)
	if err != nil {
		return nil, err
	}
	names := map[uint32]string{}
	for _, login := range logins {
		child, err := tx.ChildByID(login.ChildID)
		if err != nil {
			return nil, err
		}
		names[login.UID] = child.Name
	}
	var rows []activityRow
	for _, event := range events[:min(len(events), maxActivityShown)] {
		who, linked := names[event.UID]
		if !linked {
			who = fmt.Sprintf("uid %d", event.UID)
		}
		rows = append(rows, activityRow{
			When: event.At.In(w.location).Format("Mon 2 Jan 15:04"),
			Text: describeEvent(event, who),
		})
	}
	return rows, nil
}

// setMode arms the computer or puts it back in test mode; its client follows at its next poll.
func (w *Web) setMode(rw http.ResponseWriter, r *http.Request, _ string) {
	id, ok := pathID(rw, r)
	if !ok {
		return
	}
	choices := map[string]bool{"armed": true, "test": false}
	armed, valid := choices[r.PostFormValue("mode")]
	if !valid {
		http.Error(rw, "mode must be armed or test", http.StatusBadRequest)
		return
	}
	var name string
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		computer, err := tx.ComputerByID(id)
		if err != nil {
			return err
		}
		name = computer.Name
		return tx.SetArmed(id, armed)
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	message := fmt.Sprintf("%s goes back to test mode at its next check-in", name)
	if armed {
		message = fmt.Sprintf("%s is armed from its next check-in", name)
	}
	w.redirectWithFlash(rw, r, fmt.Sprintf("/computers/%d", id), message)
}

// testModeComputers names the computers of the logins that are in test mode, sorted and without
// repeats, for the line on the child's overview.
func testModeComputers(logins []store.Login, computers map[int64]store.Computer, childID int64) []string {
	var names []string
	for _, login := range logins {
		computer := computers[login.ComputerID]
		if login.ChildID == childID && isInTestMode(computer) {
			names = append(names, computer.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
