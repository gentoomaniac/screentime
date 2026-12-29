package server

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gentoomaniac/screentime/pkg/rules"
)

// parseWindows reads time windows written as "09:00-11:00, 15:00-17:00". An end of 24:00 is the
// end of the day. Empty text means no windows.
func parseWindows(text string) ([]rules.Window, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var windows []rules.Window
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		startText, endText, found := strings.Cut(part, "-")
		if !found {
			return nil, fmt.Errorf("%q: want HH:MM-HH:MM, like 09:00-11:00", part)
		}
		start, err := parseClock(startText)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", part, err)
		}
		end, err := parseClock(endText)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", part, err)
		}
		if start >= end {
			return nil, fmt.Errorf("%q: the start must be before the end (a window does not cross midnight; use 22:00-24:00 and 00:00-01:00)", part)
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

func formatWindows(windows []rules.Window) string {
	parts := make([]string, len(windows))
	for i, w := range windows {
		parts[i] = formatClock(w.Start) + "-" + formatClock(w.End)
	}
	return strings.Join(parts, ", ")
}

func formatClock(minute int) string {
	return fmt.Sprintf("%02d:%02d", minute/60, minute%60)
}
