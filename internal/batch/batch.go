// Package batch holds the propagation-batch rules that are not HTTP: the
// vocabularies a batch record and its log use, date checking, and where a
// batch sat over time (for the measured-conditions rows of the export).
package batch

import (
	"regexp"
	"time"

	"propagation-controller/internal/storage"
)

// The vocabularies mirror Long Watch's so a file moves between them unchanged.
var (
	Methods = map[string]bool{"": true, "water_rooting": true, "perlite_coir": true,
		"direct_stick": true, "flood_tray": true, "cold_moist_strat": true, "warm_strat": true,
		"scarification": true, "direct_sow": true, "other": true}
	Statuses = map[string]bool{"active": true, "rooted": true, "hardening": true,
		"planted_out": true, "failed": true, "archived": true}
	// Events a person may log. "started" and "moved" are also written by the
	// controller itself; "conditions" exists only in the export.
	Events = map[string]bool{"sown": true, "germinated": true, "counted": true,
		"potted_up": true, "moved": true, "planted_out": true, "lost": true, "note": true}
	dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// DateLayout is how batch and log dates are written.
const DateLayout = "2006-01-02"

// ValidDate reports whether s is a real calendar date written YYYY-MM-DD.
func ValidDate(s string) bool {
	if !dateRe.MatchString(s) {
		return false
	}
	_, err := time.Parse(DateLayout, s)
	return err == nil
}

// Span is a stretch of days a batch sat on one shelf: [From, To).
type Span struct {
	ZoneKey  string
	From, To time.Time
}

// Spans reads a batch's log for where it sat and when. A "started" or
// "moved" line opens a span on its shelf and closes the one before; a
// "planted_out" line closes the last. An open span runs to `until`.
func Spans(log []storage.BatchLogEntry, until time.Time) []Span {
	var spans []Span
	var cur *Span
	closeAt := func(t time.Time) {
		if cur != nil {
			if t.After(cur.From) {
				cur.To = t
				spans = append(spans, *cur)
			}
			cur = nil
		}
	}
	for _, e := range log {
		if e.Event != "started" && e.Event != "moved" && e.Event != "planted_out" {
			continue
		}
		day, err := time.ParseInLocation(DateLayout, e.OccurredOn, until.Location())
		if err != nil {
			continue
		}
		closeAt(day)
		if e.Event != "planted_out" && e.ZoneKey != "" {
			cur = &Span{ZoneKey: e.ZoneKey, From: day}
		}
	}
	closeAt(until)
	return spans
}

// WeekChunks cuts a span at Monday midnights, so measured conditions are
// reported a week at a time.
func WeekChunks(sp Span) []Span {
	var out []Span
	from := sp.From
	for from.Before(sp.To) {
		daysToMonday := (8 - int(from.Weekday())) % 7
		if daysToMonday == 0 {
			daysToMonday = 7
		}
		to := time.Date(from.Year(), from.Month(), from.Day()+daysToMonday, 0, 0, 0, 0, from.Location())
		if to.After(sp.To) {
			to = sp.To
		}
		out = append(out, Span{ZoneKey: sp.ZoneKey, From: from, To: to})
		from = to
	}
	return out
}
