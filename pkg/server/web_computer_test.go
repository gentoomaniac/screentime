package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// pollWithInfoAs polls as the computer, the way a client that reports its system does.
func (e *webEnv) pollWithInfoAs(token string, info *screentimev1.SystemInfo) {
	e.t.Helper()
	service := &ClientService{Store: e.store, Location: time.UTC, Now: func() time.Time { return e.now }, Pusher: e.pusher}
	request := connect.NewRequest(&screentimev1.PollRequest{SystemInfo: info})
	request.Header().Set("Authorization", "Bearer "+token)
	if _, err := service.Poll(context.Background(), request); err != nil {
		e.t.Fatal(err)
	}
}

func (e *webEnv) computerPath(computer store.Computer) string {
	return fmt.Sprintf("/computers/%d", computer.ID)
}

func (e *webEnv) wantPageWith(path string, wants ...string) string {
	e.t.Helper()
	rec := e.get(path)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET %s = %d", path, rec.Code)
	}
	page := rec.Body.String()
	for _, want := range wants {
		if !strings.Contains(page, want) {
			e.t.Errorf("%s lacks %q:\n%s", path, want, page)
		}
	}
	return page
}

func TestComputerPageSaysNotReportedUntilTheFirstPoll(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")

	page := e.wantPageWith(e.computerPath(computer),
		"Not reported yet: the client has not polled", "<th scope=\"row\">Last report</th><td>Never</td>", "No logins are linked")
	if strings.Contains(page, "Kernel") {
		t.Error("the page lists system facts nobody reported")
	}
	e.wantPageWith("/computers", `<a href="/computers/1">desktop</a>`, "<p>Not reported yet</p>")
}

func TestComputerPageSaysWhenTheClientIsOlderThanTheServer(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	e.pollAs(token)

	page := e.wantPageWith(e.computerPath(computer),
		"The client is older than this server", "<th scope=\"row\">Last report</th><td>0 s ago</td>")
	if strings.Contains(page, "Not reported yet") || strings.Contains(page, "Kernel") {
		t.Error("an older client's computer shown as never reported, or with facts")
	}
	e.wantPageWith("/computers", "<p>last report 0 s ago</p>")
}

func TestComputerPageShowsWhatTheClientReported(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	e.pollWithInfoAs(token, &screentimev1.SystemInfo{
		Hostname: "kid-pc", OsName: "Gentoo Linux", Kernel: "6.18.63-gentoo", Architecture: "amd64",
		CpuModel: "AMD Ryzen 5 5600", CpuCores: 12, MemoryBytes: 16 << 30,
		BootTime: e.now.Add(-5 * time.Hour).Unix(), ClientVersion: "v1.2.3",
	})
	e.now = e.now.Add(5 * time.Minute)

	page := e.wantPageWith(e.computerPath(computer),
		"<td>desktop</td>", "<td>kid-pc</td>", "<td>Gentoo Linux</td>", "<td>6.18.63-gentoo</td>", "<td>amd64</td>",
		"<td>AMD Ryzen 5 5600, 12 threads</td>", "<td>16 GB</td>", "<td>Tue 29 Dec 07:00</td>", "<td>v1.2.3</td>", "<td>5 min ago</td>")
	if strings.Contains(page, "Not reported") || strings.Contains(page, "older than this server") {
		t.Error("a reported computer is said not to be")
	}
	e.wantPageWith("/computers", "<p>Gentoo Linux · last report 5 min ago</p>")
}

func TestComputerPageSaysUnknownForWhatTheClientCouldNotRead(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, token := e.addComputer("desktop")
	e.pollWithInfoAs(token, &screentimev1.SystemInfo{Hostname: "kid-pc", ClientVersion: "v1"})

	page := e.wantPageWith(e.computerPath(computer), "<td>kid-pc</td>")
	for _, label := range []string{"OS", "Kernel", "Architecture", "CPU", "Memory", "Up since"} {
		if want := fmt.Sprintf("<th scope=\"row\">%s</th><td>Unknown</td>", label); !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	e.wantPageWith("/computers", "<p>last report 0 s ago</p>")
}

func TestComputerPageAddsUpWhatTheChildrenUsedOnThatComputerOnly(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	e.seedHistory(40, "desktop", "laptop")
	desktop := e.dump().Computers[0]
	// What seedHistory gave the desktop: (day*7)%80 + 10 minutes, with day the days back from today.
	var today, week, month int
	for day := range monthDays {
		minutes := (day*7)%80 + 10
		month += minutes
		if day < weekDays {
			week += minutes
		}
		if day == 0 {
			today = minutes
		}
	}

	page := e.wantPageWith(e.computerPath(desktop),
		"<th scope=\"row\">Anna</th>", fmt.Sprintf("<td>%d min</td><td>%d min</td><td>%d min</td>", today, week, month),
		"<h3>Anna, per day</h3>", "<svg")
	if strings.Contains(page, "laptop") {
		t.Error("the laptop's use shows on the desktop's page")
	}
	if strings.Contains(page, "Statistics are off") {
		t.Error("statistics said to be off")
	}
}

func TestComputerPageSaysWhenStatisticsAreOffForAChild(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")
	e.link("Anna", "desktop", 1000, nil)
	e.inTx(func(tx *store.Tx) error { return tx.SetStatistics(e.anna.ID, false) })

	e.wantPageWith(e.computerPath(computer), "Statistics are off for Anna, so only the current and the previous budget day are kept.")
}

func TestComputerPageIsPartOfTheComputersSection(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	computer, _ := e.addComputer("desktop")

	e.wantPageWith(e.computerPath(computer), `<a href="/computers" aria-current="page">`, "<h1>desktop</h1>")
}

func TestComputerPageRefusesWhatIsNoComputer(t *testing.T) {
	e := newWebEnv(t)
	e.logIn()
	for _, path := range []string{"/computers/7", "/computers/x"} {
		if rec := e.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestUsageTotalsCountTheDayTheWeekAndTheMonth(t *testing.T) {
	today := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	rows := []store.ComputerDay{
		{BudgetDay: "2026-11-30", Minutes: 1000}, // 29 days back: the 30th day
		{BudgetDay: "2026-12-22", Minutes: 100},  // 7 days back: just not in the week
		{BudgetDay: "2026-12-23", Minutes: 10},   // 6 days back: the week's first
		{BudgetDay: "2026-12-29", Minutes: 1},
	}

	day, week, month := usageTotals(rows, today)

	if day != 1 || week != 11 || month != 1111 {
		t.Errorf("today %d, week %d, month %d; want 1, 11, 1111", day, week, month)
	}
}

func TestLastReportTextUsesTheLargestUnit(t *testing.T) {
	for since, want := range map[time.Duration]string{
		30 * time.Second: "30 s ago",
		5 * time.Minute:  "5 min ago",
		3 * time.Hour:    "3 h ago",
		47 * time.Hour:   "47 h ago",
		72 * time.Hour:   "3 days ago",
	} {
		if got := lastReportText(since); got != want {
			t.Errorf("lastReportText(%v) = %q, want %q", since, got, want)
		}
	}
}
