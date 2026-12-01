package storage

import (
	"database/sql"
	"testing"
)

func mkZone(t *testing.T, db *sql.DB, key string, enabled bool) int64 {
	t.Helper()
	zr := NewZoneRepo(db)
	if err := zr.Insert(Zone{ZoneKey: key, Name: key, ValveRelayChannel: 2, Enabled: enabled, MaxFloodSeconds: 60, MaxPumpSeconds: 60, ConfigJSON: "{}"}); err != nil {
		t.Fatalf("zone %s: %v", key, err)
	}
	z, _ := zr.GetByKey(key)
	return z.ID
}

func TestMoistureGetByZoneIDMissingReturnsNilNil(t *testing.T) {
	db := openTestDB(t)
	id := mkZone(t, db, "zone_1", true)
	m, err := NewMoistureRuleRepo(db).GetByZoneID(id)
	if m != nil || err != nil {
		t.Fatalf("no rule = %+v, %v; want nil, nil", m, err)
	}
}

// Upsert keeps exactly one rule per zone, replacing the old one, and the
// nullable limits round-trip both set and unset. The joined zone_key comes
// back with the rule.
func TestMoistureUpsertReplacesOneRulePerZone(t *testing.T) {
	db := openTestDB(t)
	r := NewMoistureRuleRepo(db)
	id := mkZone(t, db, "zone_1", true)
	rec, maxC := 35.0, 4
	first := MoistureRule{ZoneID: id, Enabled: true, SensorKey: "soil_zone_1_moisture", TriggerBelow: 25,
		RecoveredAbove: &rec, RunDurationSeconds: 1020, MinimumIntervalMinutes: 240, MaxCyclesPerDay: &maxC, SensorOfflineBehavior: "lockout"}
	if err := r.Upsert(first); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetByZoneID(id)
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if got.ZoneKey != "zone_1" || !got.Enabled || got.TriggerBelow != 25 || got.RunDurationSeconds != 1020 ||
		got.RecoveredAbove == nil || *got.RecoveredAbove != 35 || got.MaxCyclesPerDay == nil || *got.MaxCyclesPerDay != 4 ||
		got.SensorOfflineBehavior != "lockout" || got.MinimumIntervalMinutes != 240 {
		t.Errorf("first rule = %+v", got)
	}

	second := MoistureRule{ZoneID: id, Enabled: false, SensorKey: "soil_zone_1_moisture", TriggerBelow: 20,
		RunDurationSeconds: 600, MinimumIntervalMinutes: 120, SensorOfflineBehavior: "ignore"}
	if err := r.Upsert(second); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM moisture_control_rules WHERE zone_id = ?`, id).Scan(&n)
	if n != 1 {
		t.Fatalf("rules for zone = %d, want 1", n)
	}
	got, _ = r.GetByZoneID(id)
	if got.Enabled || got.TriggerBelow != 20 || got.RecoveredAbove != nil || got.MaxCyclesPerDay != nil || got.SensorOfflineBehavior != "ignore" {
		t.Errorf("replaced rule = %+v", got)
	}
}

// A failed insert (unknown zone, refused by the foreign key) rolls back, so
// no half-applied state is left.
func TestMoistureUpsertUnknownZoneFails(t *testing.T) {
	db := openTestDB(t)
	r := NewMoistureRuleRepo(db)
	if err := r.Upsert(MoistureRule{ZoneID: 42, SensorKey: "k", TriggerBelow: 1, RunDurationSeconds: 1, SensorOfflineBehavior: "lockout"}); err == nil {
		t.Fatal("upsert for a missing zone succeeded")
	}
	// The connection is usable afterwards (the tx was rolled back, not leaked).
	id := mkZone(t, db, "zone_1", true)
	if err := r.Upsert(MoistureRule{ZoneID: id, SensorKey: "k", TriggerBelow: 1, RunDurationSeconds: 1, SensorOfflineBehavior: "lockout"}); err != nil {
		t.Fatalf("upsert after failure: %v", err)
	}
}

// ListEnabled returns only enabled rules on enabled zones, by zone_key.
func TestMoistureListEnabledNeedsRuleAndZoneEnabled(t *testing.T) {
	db := openTestDB(t)
	r := NewMoistureRuleRepo(db)
	z3 := mkZone(t, db, "zone_3", true)
	z1 := mkZone(t, db, "zone_1", true)
	z2 := mkZone(t, db, "zone_2", false) // zone off
	z4 := mkZone(t, db, "zone_4", true)
	for id, en := range map[int64]bool{z1: true, z2: true, z3: true, z4: false} {
		if err := r.Upsert(MoistureRule{ZoneID: id, Enabled: en, SensorKey: "k", TriggerBelow: 1, RunDurationSeconds: 1, SensorOfflineBehavior: "lockout"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.ListEnabled()
	if err != nil || len(got) != 2 || got[0].ZoneKey != "zone_1" || got[1].ZoneKey != "zone_3" {
		t.Fatalf("ListEnabled = %+v (%v), want zone_1, zone_3", got, err)
	}
}
