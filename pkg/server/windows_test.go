package server

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

func TestParseWindows(t *testing.T) {
	for _, test := range []struct {
		text    string
		want    []rules.Window
		wantErr string // part of the message; empty means no error
	}{
		{text: "", want: nil},
		{text: "  ", want: nil},
		{text: "09:00-11:00", want: []rules.Window{{Start: 540, End: 660}}},
		{text: " 09:00 - 11:00 ,15:00-17:30 ", want: []rules.Window{{Start: 540, End: 660}, {Start: 900, End: 1050}}},
		{text: "9:05-10:00", want: []rules.Window{{Start: 545, End: 600}}},
		{text: "00:00-24:00", want: []rules.Window{{Start: 0, End: 1440}}},
		{text: "09:00", wantErr: `"09:00": want HH:MM-HH:MM`},
		{text: "09:00-11:00,", wantErr: `"": want HH:MM-HH:MM`},
		{text: "09:00-11:00; 15:00-17:00", wantErr: "is not a time"},
		{text: "9-11", wantErr: `"9" is not a time like 09:30`},
		{text: "09:60-11:00", wantErr: `"09:60" is not a time`},
		{text: "09:5-11:00", wantErr: `"09:5" is not a time`},
		{text: "+9:00-11:00", wantErr: `"+9:00" is not a time`},
		{text: "09:+5-11:00", wantErr: `"09:+5" is not a time`},
		{text: "ab:cd-11:00", wantErr: `"ab:cd" is not a time`},
		{text: "-1:00-2:00", wantErr: "is not a time"},
		{text: "09:00-24:01", wantErr: `"24:01" is after 24:00`},
		{text: "11:00-09:00", wantErr: "the start must be before the end"},
		{text: "09:00-09:00", wantErr: "the start must be before the end"},
	} {
		t.Run(test.text, func(t *testing.T) {
			got, err := parseWindows(test.text)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("parseWindows(%q) error = %v, want one containing %q", test.text, err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseWindows(%q): %v", test.text, err)
			}
			if diff := cmp.Diff(test.want, got); diff != "" {
				t.Errorf("parseWindows(%q) (-want +got):\n%s", test.text, diff)
			}
		})
	}
}

func TestFormatWindowsReadsBackAsParsed(t *testing.T) {
	windows := []rules.Window{{Start: 0, End: 65}, {Start: 900, End: 1440}}
	text := formatWindows(windows)
	if text != "00:00-01:05, 15:00-24:00" {
		t.Errorf("formatWindows = %q", text)
	}
	if got, err := parseWindows(text); err != nil || cmp.Diff(windows, got) != "" {
		t.Errorf("parseWindows(%q) = %v, %v; want the windows back", text, got, err)
	}
}
