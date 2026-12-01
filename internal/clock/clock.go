// Package clock holds the wall-clock helpers the lighting, fan and
// automation schedulers share: "HH:MM" times, daily windows that may
// wrap past midnight, and mon..sun day lists.
package clock

import (
	"fmt"
	"strings"
	"time"
)

// ParseHHMM reads a 24-hour "HH:MM" time as minutes since midnight.
func ParseHHMM(v string) (int, error) {
	t, err := time.Parse("15:04", v)
	if err != nil {
		return 0, fmt.Errorf("time %q must be HH:MM (24h)", v)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// MinuteOfDay is t's minutes since midnight in t's own location.
func MinuteOfDay(t time.Time) int { return t.Hour()*60 + t.Minute() }

// InWindow reports whether minute m falls in [start, end). A window with
// end before start wraps past midnight; start == end is an empty window.
func InWindow(m, start, end int) bool {
	if start < end {
		return m >= start && m < end
	}
	if start == end {
		return false
	}
	return m >= start || m < end
}

// weekdays are the day names a schedule's day list may use.
var weekdays = map[string]bool{"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true}

// ValidateDays checks a schedule day list: each entry is mon..sun, in any case.
func ValidateDays(days []string) error {
	for _, d := range days {
		if !weekdays[strings.ToLower(d)] {
			return fmt.Errorf("invalid day %q (use mon..sun)", d)
		}
	}
	return nil
}

// OnDay reports whether t's weekday, in t's own location, is in days
// (mon..sun, any case). An empty list means every day.
func OnDay(days []string, t time.Time) bool {
	if len(days) == 0 {
		return true
	}
	day := strings.ToLower(t.Weekday().String()[:3])
	for _, d := range days {
		if strings.ToLower(d) == day {
			return true
		}
	}
	return false
}
