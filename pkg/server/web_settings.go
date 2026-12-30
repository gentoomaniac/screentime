package server

import (
	"net/http"

	"github.com/gentoomaniac/screentime/pkg/store"
)

type settingsPage struct {
	page
	pushPage
	Retentions []retentionChoice
	Saved      bool
}

type retentionChoice struct {
	Value, Label string
	Chosen       bool
}

var retentionLabels = map[store.Retention]string{
	store.Retention90Days:  "90 days",
	store.Retention1Year:   "1 year",
	store.Retention2Years:  "2 years",
	store.RetentionForever: "forever",
}

func (w *Web) showSettings(rw http.ResponseWriter, r *http.Request, csrf string) {
	data := settingsPage{page: page{Title: "Settings", CSRF: csrf, LoggedIn: true}, Saved: r.URL.Query().Has("saved")}
	err := w.store.InTx(r.Context(), func(tx *store.Tx) error {
		retention, err := tx.Retention()
		if err != nil {
			return err
		}
		if data.pushPage, err = w.pushPage(tx, r); err != nil {
			return err
		}
		for _, choice := range store.Retentions {
			data.Retentions = append(data.Retentions, retentionChoice{Value: string(choice), Label: retentionLabels[choice], Chosen: choice == retention})
		}
		return nil
	})
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.render(rw, http.StatusOK, "settings", data)
}

func (w *Web) saveSettings(rw http.ResponseWriter, r *http.Request, csrf string) {
	retention := store.Retention(r.PostFormValue("retention"))
	if _, known := retentionLabels[retention]; !known {
		http.Error(rw, "unknown retention", http.StatusBadRequest)
		return
	}
	if err := w.store.InTx(r.Context(), func(tx *store.Tx) error { return tx.SetRetention(retention) }); err != nil {
		w.fail(rw, r, err)
		return
	}
	http.Redirect(rw, r, "/settings?saved", http.StatusSeeOther)
}
