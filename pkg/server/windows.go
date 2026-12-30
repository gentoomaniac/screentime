package server

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// zipWindowForms pairs the posted starts with the posted ends. A form that sends one list shorter
// than the other has the missing times empty, which parseWindows then refuses.
func zipWindowForms(starts, ends []string) []windowForm {
	forms := make([]windowForm, max(len(starts), len(ends)))
	for i := range forms {
		if i < len(starts) {
			forms[i].Start = starts[i]
		}
		if i < len(ends) {
			forms[i].End = ends[i]
		}
	}
	return forms
}

// parseWindows reads windows from their start and end times. A row with both empty is an unused
// row of the editor and is skipped. An end of 24:00 is the end of the day.
func parseWindows(forms []windowForm) ([]rules.Window, error) {
	var windows []rules.Window
	for _, form := range forms {
		if strings.TrimSpace(form.Start) == "" && strings.TrimSpace(form.End) == "" {
			continue
		}
		start, err := parseClock(form.Start)
		if err != nil {
			return nil, err
		}
		end, err := parseClock(form.End)
		if err != nil {
			return nil, err
		}
		if start >= end {
			return nil, fmt.Errorf("%s-%s: the start must be before the end (a window does not cross midnight; use 22:00-24:00 and 00:00-01:00)", formatClock(start), formatClock(end))
		}
		windows = append(windows, rules.Window{Start: start, End: end})
	}
	return windows, nil
}

// parseClock reads "HH:MM" as minutes after midnight, up to 24:00.
func parseClock(text string) (int, error) {
	text = strings.TrimSpace(text)
	hourText, minuteText, found := strings.Cut(text, ":")
	if !found || !isDigits(hourText, 1, 2) || !isDigits(minuteText, 2, 2) {
		return 0, fmt.Errorf("%q is not a time like 09:30", text)
	}
	hour, _ := strconv.Atoi(hourText)
	minute, _ := strconv.Atoi(minuteText)
	if minute > 59 {
		return 0, fmt.Errorf("%q is not a time like 09:30", text)
	}
	if total := hour*60 + minute; total <= 24*60 {
		return total, nil
	}
	return 0, fmt.Errorf("%q is after 24:00", text)
}

func isDigits(text string, minLength, maxLength int) bool {
	return len(text) >= minLength && len(text) <= maxLength && strings.Trim(text, "0123456789") == ""
}

func formatClock(minute int) string {
	return fmt.Sprintf("%02d:%02d", minute/60, minute%60)
}
