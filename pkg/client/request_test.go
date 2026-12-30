package client

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

func asUser(uid uint32) func(net.Conn) (uint32, error) {
	return func(net.Conn) (uint32, error) { return uid, nil }
}

func TestStatusAnswersWithOneJSONLine(t *testing.T) {
	captureLogs(t)
	path := startCheckServer(t, statusState(map[string]int64{day: 630}), time.Second)

	// This is the shape design/applet.md documents; the applet parses it.
	const want = `{"managed":true,"allowed":true,"minutes_left":100,"budget_day":"2026-12-29","used_minutes":10,` +
		`"next_change":"2026-12-29T13:40:00Z","rules":{"reset_minute":0,"days":[` +
		`{"budget_minutes":90,"allowed":[],"denied":[]},{"budget_minutes":90,"allowed":[],"denied":[]},` +
		`{"budget_minutes":120,"allowed":[],"denied":[]},{"budget_minutes":60,"allowed":[],"denied":[]},` +
		`{"budget_minutes":90,"allowed":[],"denied":[]},{"budget_minutes":90,"allowed":[],"denied":[]},` +
		`{"budget_minutes":90,"allowed":[],"denied":[]}]}}`
	if got := exchange(t, path, "status kid\n"); got != want {
		t.Errorf("status kid:\n got %s\nwant %s", got, want)
	}
}

func TestStatusAnswersACallerOnlyAboutTheirOwnAccount(t *testing.T) {
	state := statusState(map[string]int64{day: 630})
	const refused = "socket: asked about another account"
	for name, tc := range map[string]struct {
		peer        uint32
		request     string
		wantManaged bool
		wantError   string
		logs        []string
	}{
		"themselves, without a name": {1000, "status\n", true, "", nil},
		"themselves, by name":        {1000, "status kid\n", true, "", nil},
		"another account":            {1000, "status parent\n", false, "not allowed", []string{refused}},
		"an unknown account":         {1000, "status ghost\n", false, "not allowed", []string{refused}},
		"root, anybody":              {0, "status kid\n", true, "", nil},
		"root, an unknown name":      {0, "status ghost\n", false, "unknown user", nil},
		"root, an unmanaged name":    {0, "status parent\n", false, "", nil},
		"an unmanaged caller":        {1001, "status\n", false, "", nil},
		"two names":                  {0, "status kid parent\n", false, "malformed request", nil},
	} {
		t.Run(name, func(t *testing.T) {
			captureLogs(t, tc.logs...)
			path := startCheckServerFor(t, state, time.Second, asUser(tc.peer))
			got := exchange(t, path, tc.request)
			if tc.wantError != "" {
				if got != "error "+tc.wantError {
					t.Errorf("answer %q, want error %q", got, tc.wantError)
				}
				return
			}
			var report StatusReport
			if err := json.Unmarshal([]byte(got), &report); err != nil {
				t.Fatalf("answer %q is no status: %v", got, err)
			}
			if report.Managed != tc.wantManaged {
				t.Errorf("managed = %v, want %v in %s", report.Managed, tc.wantManaged, got)
			}
		})
	}
}

func TestReportShowsGrantAndRequest(t *testing.T) {
	captureLogs(t)
	state := statusState(map[string]int64{day: 630})
	user := state.Users[1000]
	user.Answer.Grant = rules.Grant{Until: noon.Add(30 * time.Minute), Counts: true}
	user.Answer.Rules.Allowed[2] = []rules.Window{{Start: 540, End: 1080}}
	user.Answer.Rules.Denied[2] = []rules.Window{{Start: 720, End: 780}}
	user.Request = &Request{ID: "r1", SpanMinutes: 60, Note: "homework", Made: noon.Add(-time.Minute), State: RequestApproved, GrantedMinutes: 30}

	got, err := state.Report(1000, noon)
	if err != nil {
		t.Fatal(err)
	}
	want := StatusReport{
		Managed: true, Allowed: true, MinutesLeft: 100, BudgetDay: day, UsedMinutes: 10,
		NextChange: "2026-12-29T12:30:00Z",
		Grant:      &GrantReport{Until: "2026-12-29T12:30:00Z", Counts: true},
		Rules: &RulesReport{Days: []DayReport{
			{BudgetMinutes: 90, Allowed: []WindowReport{}, Denied: []WindowReport{}},
			{BudgetMinutes: 90, Allowed: []WindowReport{}, Denied: []WindowReport{}},
			{BudgetMinutes: 120, Allowed: []WindowReport{{540, 1080}}, Denied: []WindowReport{{720, 780}}},
			{BudgetMinutes: 60, Allowed: []WindowReport{}, Denied: []WindowReport{}},
			{BudgetMinutes: 90, Allowed: []WindowReport{}, Denied: []WindowReport{}},
			{BudgetMinutes: 90, Allowed: []WindowReport{}, Denied: []WindowReport{}},
			{BudgetMinutes: 90, Allowed: []WindowReport{}, Denied: []WindowReport{}},
		}},
		Request: &RequestReport{SpanMinutes: 60, Note: "homework", Made: "2026-12-29T11:59:00Z", State: "approved"},
		Answer:  &AnswerReport{State: "approved", SpanMinutes: 30},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("report (-want +got):\n%s", diff)
	}

	user.Request.State = RequestPending
	if got, _ = state.Report(1000, noon); got.Request.State != "pending" || got.Answer != nil {
		t.Errorf("pending request: %+v answer %+v, want pending and no answer", got.Request, got.Answer)
	}
}

func TestRequestQueuesForTheCaller(t *testing.T) {
	captureLogs(t)
	path, source := startRequestServer(t, statusState(map[string]int64{day: 630}), time.Second, asUser(1000))

	for _, tc := range []struct {
		request string
		want    Request
	}{
		{"request 60 finishing homework\n", Request{ID: "request-1", SpanMinutes: 60, Note: "finishing homework", Made: noon, State: RequestPending}},
		{"request day\n", Request{ID: "request-2", SpanMinutes: 0, Made: noon, State: RequestPending}},
		{"request 15   spaces around  \n", Request{ID: "request-3", SpanMinutes: 15, Note: "spaces around", Made: noon, State: RequestPending}},
		{"request 180 " + strings.Repeat("é", 200) + "\n", Request{ID: "request-4", SpanMinutes: 180, Note: strings.Repeat("é", 200), Made: noon, State: RequestPending}},
	} {
		source.now = source.now.Add(minRequestInterval)
		tc.want.Made = source.now
		if got := exchange(t, path, tc.request); got != "ok" {
			t.Fatalf("%.30q: answer %q, want ok", tc.request, got)
		}
		// Each one replaces the one before.
		if diff := cmp.Diff(map[uint32]Request{1000: tc.want}, source.requests); diff != "" {
			t.Errorf("%.30q: requests (-want +got):\n%s", tc.request, diff)
		}
	}
}

func TestRequestRefusesWhatIsNotValid(t *testing.T) {
	captureLogs(t)
	state := statusState(map[string]int64{day: 630})
	for name, tc := range map[string]struct {
		peer    uint32
		request string
		want    string
	}{
		"no span":         {1000, "request\n", "error span must be 15, 30, 60, 120, 180 or day"},
		"unknown span":    {1000, "request 45 hi\n", "error span must be 15, 30, 60, 120, 180 or day"},
		"zero span":       {1000, "request 0\n", "error span must be 15, 30, 60, 120, 180 or day"},
		"note too long":   {1000, "request 30 " + strings.Repeat("a", 201) + "\n", "error note longer than 200 characters"},
		"tab in the note": {1000, "request 30 a\tb\n", "error note has characters that can't be shown"},
		"control in note": {1000, "request 30 a\x1bb\n", "error note has characters that can't be shown"},
		"invalid UTF-8":   {1000, "request 30 a\xffb\n", "error note has characters that can't be shown"},
		"unmanaged":       {1001, "request 30\n", "error not managed"},
		"too long":        {1000, "request 30 " + strings.Repeat("é", maxRequestBytes) + "\n", "error request too long"},
	} {
		t.Run(name, func(t *testing.T) {
			path, source := startRequestServer(t, state, time.Second, asUser(tc.peer))
			if got := exchange(t, path, tc.request); got != tc.want {
				t.Errorf("answer %q, want %q", got, tc.want)
			}
			if len(source.requests) != 0 {
				t.Errorf("stored %+v, want nothing", source.requests)
			}
		})
	}
}

func TestRequestsComeAtMostOncePerMinutePerUser(t *testing.T) {
	captureLogs(t)
	path, source := startRequestServer(t, statusState(map[string]int64{day: 630}), time.Second, asUser(1000))

	if got := exchange(t, path, "request 15\n"); got != "ok" {
		t.Fatalf("first request: %q", got)
	}
	source.now = source.now.Add(minRequestInterval - time.Second)
	if got := exchange(t, path, "request 30\n"); got != "error too soon" {
		t.Errorf("a second one within the minute: %q, want error too soon", got)
	}
	if got := source.requests[1000]; got.SpanMinutes != 15 {
		t.Errorf("the refused request replaced the stored one: %+v", got)
	}
	source.now = source.now.Add(time.Second)
	if got := exchange(t, path, "request 30\n"); got != "ok" {
		t.Errorf("a request after the minute: %q, want ok", got)
	}
}

func TestAskStatusAndRequestOverTheSocket(t *testing.T) {
	captureLogs(t, "socket: asked about another account")
	path, source := startRequestServer(t, statusState(map[string]int64{day: 630}), time.Second, asUser(1000))

	if err := AskRequest(context.Background(), path, "120", "movie night"); err != nil {
		t.Fatal(err)
	}
	if want := (Request{ID: "request-1", SpanMinutes: 120, Note: "movie night", Made: noon, State: RequestPending}); source.requests[1000] != want {
		t.Errorf("stored %+v, want %+v", source.requests[1000], want)
	}
	if err := AskRequest(context.Background(), path, "45", ""); err == nil || err.Error() != "span must be 15, 30, 60, 120, 180 or day" {
		t.Errorf("a bad span: error %v", err)
	}

	report, err := AskStatus(context.Background(), path, "")
	if err != nil || !report.Managed || report.MinutesLeft != 100 {
		t.Errorf("status = %+v, %v; want managed with 100 minutes left", report, err)
	}
	// The caller is not root, so naming another user is refused.
	if _, err := AskStatus(context.Background(), path, "parent"); err == nil || err.Error() != "not allowed" {
		t.Errorf("another user: error %v, want not allowed", err)
	}
}

func TestReportForFallsBackToTheStateFile(t *testing.T) {
	captureLogs(t, "status socket unusable, using the state file")
	dir := t.TempDir()
	stateFile := dir + "/state.json"
	if err := SaveState(stateFile, statusState(map[string]int64{day: 630})); err != nil {
		t.Fatal(err)
	}

	got, err := ReportFor(context.Background(), dir+"/missing.sock", stateFile, "kid", 0, lookupTestUser, noon)
	if err != nil || !got.Managed || got.MinutesLeft != 100 {
		t.Errorf("by name: %+v, %v; want managed with 100 minutes left", got, err)
	}
}

func TestReportForErrors(t *testing.T) {
	captureLogs(t, "status socket unusable, using the state file", "status socket unusable, using the state file")
	dir := t.TempDir()
	noSocket := dir + "/missing.sock"

	if _, err := ReportFor(context.Background(), noSocket, dir+"/state.json", "ghost", 0, lookupTestUser, noon); err == nil || err.Error() != `unknown user "ghost"` {
		t.Errorf("unknown user: error %v", err)
	}
	// No state file reads as an empty state, so the user is unmanaged.
	got, err := ReportFor(context.Background(), noSocket, dir+"/state.json", "", 1000, lookupTestUser, noon)
	if err != nil || got.Managed || !got.Allowed {
		t.Errorf("no state file: %+v, %v; want unmanaged and allowed", got, err)
	}
}

func TestCounterStoresTheRequest(t *testing.T) {
	c := newCounterTest(t, noon, statusState(map[string]int64{day: 630}))
	request := Request{ID: "r1", SpanMinutes: 30, Note: "x", Made: noon, State: RequestPending}
	c.counter.SetRequest(1000, request)
	if got := c.counter.State().Users[1000].Request; got == nil || *got != request {
		t.Errorf("request after SetRequest = %+v, want %+v", got, request)
	}
	report, err := c.counter.Report(1000, noon)
	if err != nil || report.Request == nil || report.Request.State != "pending" {
		t.Errorf("report = %+v, %v; want the pending request", report, err)
	}
}
