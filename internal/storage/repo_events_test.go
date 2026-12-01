package storage

import (
	"database/sql"
	"testing"
	"time"
)

// setEventTime moves one event's occurred_at, binding the time the same way
// Insert does so the stored text format matches.
func setEventTime(t *testing.T, db *sql.DB, id int64, at time.Time) {
	t.Helper()
	if _, err := db.Exec(`UPDATE system_events SET occurred_at = ? WHERE id = ?`, at.UTC(), id); err != nil {
		t.Fatalf("set time: %v", err)
	}
}

func TestEventInsertRoundTripsNullableFields(t *testing.T) {
	r := NewEventRepo(openTestDB(t))
	details, actor := `{"zone":"zone_1"}`, "scheduler"
	before := time.Now().Add(-time.Second)
	if err := r.Insert("warning", "moisture_trigger", "dry", &details, &actor); err != nil {
		t.Fatal(err)
	}
	if err := r.Insert("info", "boot", "started", nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := r.List(EventFilter{})
	if err != nil || len(got) != 2 {
		t.Fatalf("list = %+v (%v)", got, err)
	}
	boot, trig := got[0], got[1] // newest first
	if boot.EventType != "boot" || boot.DetailsJSON != nil || boot.Actor != nil {
		t.Errorf("boot = %+v, want nil details and actor", boot)
	}
	if trig.Level != "warning" || trig.Message != "dry" || trig.DetailsJSON == nil || *trig.DetailsJSON != details || trig.Actor == nil || *trig.Actor != actor {
		t.Errorf("trigger = %+v", trig)
	}
	if trig.OccurredAt.Before(before) || trig.OccurredAt.After(time.Now().Add(time.Second)) {
		t.Errorf("occurred_at = %v, want about now", trig.OccurredAt)
	}
}

// Newest first by occurred_at, with id breaking ties.
func TestEventListOrdersNewestFirst(t *testing.T) {
	db := openTestDB(t)
	r := NewEventRepo(db)
	for _, m := range []string{"a", "b", "c"} {
		r.Insert("info", "x", m, nil, nil)
	}
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	setEventTime(t, db, 1, base.Add(2*time.Hour)) // a newest
	setEventTime(t, db, 2, base)                  // b and c tie
	setEventTime(t, db, 3, base)
	got, _ := r.List(EventFilter{})
	if len(got) != 3 || got[0].Message != "a" || got[1].Message != "c" || got[2].Message != "b" {
		t.Fatalf("order = %v %v %v, want a c b", got[0].Message, got[1].Message, got[2].Message)
	}
}

func TestEventListFilters(t *testing.T) {
	db := openTestDB(t)
	r := NewEventRepo(db)
	r.Insert("info", "boot", "1", nil, nil)
	r.Insert("error", "boot", "2", nil, nil)
	r.Insert("error", "relay_fault", "3", nil, nil)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	setEventTime(t, db, 1, base)
	setEventTime(t, db, 2, base.Add(time.Hour))
	setEventTime(t, db, 3, base.Add(2*time.Hour))

	msgs := func(f EventFilter) string {
		got, err := r.List(f)
		if err != nil {
			t.Fatalf("list %+v: %v", f, err)
		}
		s := ""
		for _, e := range got {
			s += e.Message
		}
		return s
	}
	if got := msgs(EventFilter{Level: "error"}); got != "32" {
		t.Errorf("level=error -> %q", got)
	}
	if got := msgs(EventFilter{EventType: "boot"}); got != "21" {
		t.Errorf("type=boot -> %q", got)
	}
	if got := msgs(EventFilter{Level: "error", EventType: "boot"}); got != "2" {
		t.Errorf("level+type -> %q", got)
	}
	from, to := base.Add(time.Hour), base.Add(time.Hour)
	if got := msgs(EventFilter{From: &from, To: &to}); got != "2" {
		t.Errorf("from=to=13:00 (inclusive) -> %q", got)
	}
	from = base.Add(30 * time.Minute)
	if got := msgs(EventFilter{From: &from}); got != "32" {
		t.Errorf("from 12:30 -> %q", got)
	}
	// A bound in another zone is the same instant.
	toLocal := base.Add(90 * time.Minute).In(time.FixedZone("CST", -6*3600))
	if got := msgs(EventFilter{To: &toLocal}); got != "21" {
		t.Errorf("to 13:30Z given in CST -> %q", got)
	}
}

// Limit is honoured; 0 or anything over 500 falls back to 100.
func TestEventListLimit(t *testing.T) {
	r := NewEventRepo(openTestDB(t))
	for i := 0; i < 105; i++ {
		if err := r.Insert("info", "x", "m", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ limit, want int }{{3, 3}, {0, 100}, {-1, 100}, {501, 100}, {500, 105}} {
		if got, _ := r.List(EventFilter{Limit: c.limit}); len(got) != c.want {
			t.Errorf("limit %d -> %d rows, want %d", c.limit, len(got), c.want)
		}
	}
}

func TestEventListEmptyIsNil(t *testing.T) {
	got, err := NewEventRepo(openTestDB(t)).List(EventFilter{})
	if err != nil || got != nil {
		t.Fatalf("empty = %+v (%v)", got, err)
	}
}
