package server

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

func TestParseWindows(t *testing.T) {
	for _, test := range []struct {
		name    string
		forms   []windowForm
		want    []rules.Window
		wantErr string // part of the message; empty means no error
	}{
		{name: "none", want: nil},
		{name: "unused rows are skipped", forms: []windowForm{{}, {Start: " ", End: ""}}, want: nil},
		{name: "one", forms: []windowForm{{"09:00", "11:00"}}, want: []rules.Window{{Start: 540, End: 660}}},
		{name: "two, with blanks around", forms: []windowForm{{"", ""}, {" 09:00 ", " 11:00"}, {"15:00", "17:30"}}, want: []rules.Window{{Start: 540, End: 660}, {Start: 900, End: 1050}}},
		{name: "one-digit hour", forms: []windowForm{{"9:05", "10:00"}}, want: []rules.Window{{Start: 545, End: 600}}},
		{name: "end of the day", forms: []windowForm{{"00:00", "24:00"}}, want: []rules.Window{{Start: 0, End: 1440}}},
		{name: "no start", forms: []windowForm{{"", "11:00"}}, wantErr: `"" is not a time like 09:30`},
		{name: "no end", forms: []windowForm{{"09:00", ""}}, wantErr: `"" is not a time like 09:30`},
		{name: "text", forms: []windowForm{{"9", "11:00"}}, wantErr: `"9" is not a time like 09:30`},
		{name: "minute 60", forms: []windowForm{{"09:60", "11:00"}}, wantErr: `"09:60" is not a time`},
		{name: "one-digit minute", forms: []windowForm{{"09:5", "11:00"}}, wantErr: `"09:5" is not a time`},
		{name: "plus sign", forms: []windowForm{{"+9:00", "11:00"}}, wantErr: `"+9:00" is not a time`},
		{name: "after 24:00", forms: []windowForm{{"09:00", "24:01"}}, wantErr: `"24:01" is after 24:00`},
		{name: "backwards", forms: []windowForm{{"11:00", "09:00"}}, wantErr: "11:00-09:00: the start must be before the end"},
		{name: "empty", forms: []windowForm{{"09:00", "09:00"}}, wantErr: "09:00-09:00: the start must be before the end"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseWindows(test.forms)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("parseWindows(%v) error = %v, want one containing %q", test.forms, err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseWindows(%v): %v", test.forms, err)
			}
			if diff := cmp.Diff(test.want, got); diff != "" {
				t.Errorf("parseWindows(%v) (-want +got):\n%s", test.forms, diff)
			}
		})
	}
}

func TestZipWindowFormsPadsTheShorterList(t *testing.T) {
	got := zipWindowForms([]string{"09:00", "10:00"}, []string{"09:30"})
	if diff := cmp.Diff([]windowForm{{"09:00", "09:30"}, {"10:00", ""}}, got); diff != "" {
		t.Errorf("zipWindowForms (-want +got):\n%s", diff)
	}
}

func TestWindowsAreShownAsTheyAreParsed(t *testing.T) {
	windows := []rules.Window{{Start: 0, End: 65}, {Start: 900, End: 1440}}
	forms := windowFormsOf(windows)
	if diff := cmp.Diff([]windowForm{{"00:00", "01:05"}, {"15:00", "24:00"}}, forms); diff != "" {
		t.Errorf("windowFormsOf (-want +got):\n%s", diff)
	}
	if got, err := parseWindows(forms); err != nil || cmp.Diff(windows, got) != "" {
		t.Errorf("parseWindows(%v) = %v, %v; want the windows back", forms, got, err)
	}
}
