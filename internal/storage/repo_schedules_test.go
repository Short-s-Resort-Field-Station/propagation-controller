package storage

import "testing"

func TestScheduleGetByKeyMissingReturnsNilNil(t *testing.T) {
	s, err := NewScheduleRepo(openTestDB(t)).GetByKey("lights")
	if s != nil || err != nil {
		t.Fatalf("missing = %+v, %v", s, err)
	}
}

// Upsert inserts then updates every field in place under the same key and id,
// including turning enabled off.
func TestScheduleUpsertInsertsThenUpdates(t *testing.T) {
	r := NewScheduleRepo(openTestDB(t))
	if err := r.Upsert(ScheduleRow{ScheduleKey: "lights", Name: "Lights", Type: "lighting", Enabled: true, Timezone: "America/Chicago", RuleJSON: `{"on":"07:30","off":"17:05"}`, MissedRunPolicy: "skip"}); err != nil {
		t.Fatal(err)
	}
	first, _ := r.GetByKey("lights")
	if first == nil || first.Name != "Lights" || first.Type != "lighting" || !first.Enabled || first.Timezone != "America/Chicago" ||
		first.RuleJSON != `{"on":"07:30","off":"17:05"}` || first.MissedRunPolicy != "skip" {
		t.Fatalf("inserted = %+v", first)
	}
	if err := r.Upsert(ScheduleRow{ScheduleKey: "lights", Name: "Grow lights", Type: "fan", Enabled: false, Timezone: "UTC", RuleJSON: `{"on":"08:00"}`, MissedRunPolicy: "run_once"}); err != nil {
		t.Fatal(err)
	}
	s, _ := r.GetByKey("lights")
	if s.ID != first.ID || s.Name != "Grow lights" || s.Type != "fan" || s.Enabled || s.Timezone != "UTC" ||
		s.RuleJSON != `{"on":"08:00"}` || s.MissedRunPolicy != "run_once" {
		t.Errorf("updated = %+v", s)
	}
}

func TestScheduleListByTypeAndDelete(t *testing.T) {
	r := NewScheduleRepo(openTestDB(t))
	r.Upsert(ScheduleRow{ScheduleKey: "z_lights", Name: "b", Type: "lighting", Enabled: true, Timezone: "UTC", RuleJSON: "{}", MissedRunPolicy: "skip"})
	r.Upsert(ScheduleRow{ScheduleKey: "fan", Name: "c", Type: "fan", Enabled: true, Timezone: "UTC", RuleJSON: "{}", MissedRunPolicy: "skip"})
	r.Upsert(ScheduleRow{ScheduleKey: "a_lights", Name: "a", Type: "lighting", Enabled: true, Timezone: "UTC", RuleJSON: "{}", MissedRunPolicy: "skip"})

	got, err := r.ListByType("lighting")
	if err != nil || len(got) != 2 || got[0].ScheduleKey != "a_lights" || got[1].ScheduleKey != "z_lights" {
		t.Fatalf("ListByType = %+v (%v), want sorted by key", got, err)
	}
	if err := r.Delete("a_lights"); err != nil {
		t.Fatal(err)
	}
	if s, _ := r.GetByKey("a_lights"); s != nil {
		t.Error("deleted schedule still present")
	}
	if err := r.Delete("never"); err != nil {
		t.Errorf("delete unknown: %v", err)
	}
	if got, _ := r.ListByType("irrigation"); got != nil {
		t.Errorf("empty type = %+v, want nil", got)
	}
}
