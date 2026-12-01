package storage

import "time"

// How times are stored.
//
// The convention for new tables, and for every table added since the shelf
// cameras, is RFC 3339 UTC text to the second ("2026-11-21T15:04:05Z"):
// timeText to write a column or a comparison parameter, parseTime to read
// one. Such columns sort and compare correctly as strings, which the SQL
// relies on (captured_at < ?), and SQLite's date functions understand them.
//
// The original tables (sensor_readings, irrigation_cycles, system_events,
// relay_actions, and the like) store whatever the driver writes for a
// time.Time, "2026-07-06 10:05:00 +0000 UTC", and are always written and
// compared through time.Time parameters, so the driver keeps their format
// consistent. They are not rewritten in place: on the unit that is millions
// of rows. The aggregation SQL that needs a date function from them
// slices the text (see repo_aggregates.go).

func timeText(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTime(s string) (time.Time, error) { return time.Parse(time.RFC3339, s) }

// parseTimeOpt reads a time column where "" means none.
func parseTimeOpt(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := parseTime(s)
	if err != nil {
		return nil, err
	}
	return &t, nil
}
