package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/screentime/pkg/rules"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// seedHistory gives Anna the use of the last days budget days on each of the computers, with a
// request and a grant every week, the way a family would have used the page for that long.
func (e *webEnv) seedHistory(days int, computers ...string) {
	e.t.Helper()
	e.inTx(func(tx *store.Tx) error {
		logins := make([]store.Login, len(computers))
		for i, name := range computers {
			if _, _, err := tx.AddComputer(name); err != nil {
				return err
			}
			var err error
			if logins[i], err = tx.LinkLogin("Anna", name, uint32(1000+i), nil); err != nil {
				return err
			}
		}
		for day := days - 1; day >= 0; day-- {
			at := e.now.AddDate(0, 0, -day)
			budgetDay := at.Format(time.DateOnly)
			for i, login := range logins {
				minutes := (day*7+i*29)%80 + 10
				overtime := 0
				if day%11 == 0 {
					overtime = 15
				}
				if err := tx.RecordReport(login.ID, budgetDay, minutes, overtime, false, at); err != nil {
					return err
				}
				if err := tx.RecordHours(login.ID, budgetDay, map[int]int{15: minutes / 2, 16: minutes / 3, 19 + i%3: minutes / 6}); err != nil {
					return err
				}
			}
			if day%7 != 0 {
				continue
			}
			request := store.TimeRequest{ID: fmt.Sprintf("request-%d", day), SpanMinutes: 30, Made: at}
			if _, err := tx.OfferRequest(e.anna.ID, request, at); err != nil {
				return err
			}
			if day%14 == 0 {
				if _, err := tx.AnswerRequest(e.anna.ID, request.ID, store.RequestDenied, 0, at); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.AnswerRequest(e.anna.ID, request.ID, store.RequestApproved, 30, at); err != nil {
				return err
			}
			if err := tx.SetGrant(e.anna.ID, rules.Grant{Until: at.Add(30 * time.Minute), Counts: day%3 == 0}, at, request.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (e *webEnv) childPage(query string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.get(fmt.Sprintf("/children/%d/statistics%s", e.anna.ID, query))
}

func TestStatisticsRange(t *testing.T) {
	cases := []struct {
		query   string
		status  int
		current string // the range link marked as the current one
		days    string // what the daily graph says it covers
	}{
		{"", http.StatusOK, "30d", "from 2026-11-30 to 2026-12-29"},
		{"?range=7d", http.StatusOK, "7d", "from 2026-12-23 to 2026-12-29"},
		{"?range=30d", http.StatusOK, "30d", "from 2026-11-30 to 2026-12-29"},
		{"?range=90d", http.StatusOK, "90d", "from 2026-10-01 to 2026-12-29"},
		{"?range=1y", http.StatusOK, "1y", "from 2025-12-30 to 2026-12-29"},
		{"?range=2d", http.StatusBadRequest, "", ""},
		{"?range=30D", http.StatusBadRequest, "", ""},
		{"?range=1y&range=7d", http.StatusOK, "1y", "from 2025-12-30 to 2026-12-29"}, // the first one counts
	}
	for _, c := range cases {
		t.Run(c.query, func(t *testing.T) {
			e := newWebEnv(t)
			e.logIn()
			e.seedHistory(365, "desk")
			rec := e.childPage(c.query)
			if rec.Code != c.status {
				t.Fatalf("status = %d, want %d", rec.Code, c.status)
			}
			if c.status != http.StatusOK {
				return
			}
			body := rec.Body.String()
			for _, option := range statsRanges {
				link := fmt.Sprintf(`<a href="?range=%s"`, option.Value)
				if !strings.Contains(body, link) {
					t.Errorf("no link %s", link)
				}
				if marked := strings.Contains(body, link+` aria-current="page"`); marked != (option.Value == c.current) {
					t.Errorf("link %s marked as current = %v", option.Value, marked)
				}
			}
			if !strings.Contains(body, "Daily use "+c.days) {
				t.Errorf("the daily graph does not say %q", c.days)
			}
		})
	}
}

func TestStatisticsShowFourGraphs(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(60, "desk", "laptop")
	body := e.childPage("?range=90d").Body.String()
	for _, want := range []string{
		`<h3>Use per day</h3>`, `<h3>Time of day</h3>`, `<h3>Weekly and monthly totals</h3>`, `<h3>Requests and grants</h3>`,
		`aria-label="Daily use from`, `aria-label="Use by weekday and hour`, `aria-label="Use per week`,
		`aria-label="Use per month`, `aria-label="Requests and grants per week`,
		`<details class="chart-data">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(body, `<p class="chart-empty">`) {
		t.Error("a graph with data came out empty")
	}
}

func TestStatisticsEscapeComputerNames(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(10, `<script>&"'`)
	body := e.childPage("").Body.String()
	if strings.Contains(body, "<script>") {
		t.Error("a computer name got into the page unescaped")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Error("the computer name is not on the page")
	}
}

func TestStatisticsWithoutDataShowAnEmptyState(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	body := e.childPage("").Body.String()
	if !strings.Contains(body, "Nothing was recorded in this range yet") {
		t.Error("no empty state")
	}
	if strings.Contains(body, `<svg class="chart"`) {
		t.Error("empty axes instead of an empty state")
	}
	if !strings.Contains(body, `<a href="?range=7d"`) {
		t.Error("the range switch is gone")
	}
}

func TestStatisticsOffShowsNoGraphs(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(10, "desk")
	e.inTx(func(tx *store.Tx) error { return tx.SetStatistics(e.anna.ID, false) })
	body := e.childPage("").Body.String()
	if strings.Contains(body, `<svg class="chart"`) || strings.Contains(body, "?range=") {
		t.Error("graphs or the range switch with statistics off")
	}
	if !strings.Contains(body, "Statistics are off for this child, so there are no graphs") ||
		!strings.Contains(body, `name="statistics" value="on"`) {
		t.Error("no note with a way to turn statistics on")
	}
	if rec := e.childPage("?range=2d"); rec.Code != http.StatusBadRequest {
		t.Errorf("a wrong range answered %d, want 400 also with statistics off", rec.Code)
	}
}

// The aim is under 200 ms for a year of three computers; BenchmarkStatisticsOfAYear measures it.
// The test only guards against a page that takes seconds, so it does not flake on a busy machine
// or under -race.
func TestStatisticsOfAYearAreNotSlow(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(365, "desk", "laptop", "tablet")
	start := time.Now()
	rec := e.childPage("?range=1y")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("rendering took %v, want under 1s", elapsed)
	}
}

func BenchmarkStatisticsOfAYear(b *testing.B) {
	e := newWebEnv(b)
	e.logIn()
	e.seedHistory(365, "desk", "laptop", "tablet")
	for b.Loop() {
		e.childPage("?range=1y")
	}
}

// TestWritePreview writes the child's page for a few months of use to the folder named by
// SCREENTIME_PREVIEW_DIR, for looking at the graphs in a browser. It does nothing without it.
func TestWritePreview(t *testing.T) {
	dir := os.Getenv("SCREENTIME_PREVIEW_DIR")
	if dir == "" {
		t.Skip("SCREENTIME_PREVIEW_DIR is not set")
	}
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(330, "desk", "laptop", "Anna's tablet")
	for _, name := range []string{"7d", "30d", "90d", "1y"} {
		page := e.childPage("?range=" + name).Body.String()
		if err := os.WriteFile(filepath.Join(dir, "child-"+name+".html"), []byte(page), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
