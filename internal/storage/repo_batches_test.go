package storage

import (
	"testing"
	"time"
)

// TestConditionsCountsWateringsAndMoistureRange: the weekly summary's
// numbers. Only cycles that ran the pump inside [from, to) are waterings;
// drains, purges and refusals are not. The moisture range is the lowest
// hourly min and highest hourly max in the span. Bounds given in local time
// must compare correctly against the UTC text the rows are stored as.
func TestConditionsCountsWateringsAndMoistureRange(t *testing.T) {
	db := openTestDB(t)
	zones := NewZoneRepo(db)
	probe := "soil_zone_1_moisture"
	if err := zones.Insert(Zone{ZoneKey: "zone_1", Name: "Shelf 1", ValveRelayChannel: 1, Enabled: true, SoilSensorKey: &probe}); err != nil {
		t.Fatalf("zone: %v", err)
	}
	z, _ := zones.GetByKey("zone_1")
	cycles := NewCycleRepo(db)
	secs := func(n int) *int { return &n }
	str := func(v string) *string { return &v }

	central, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	// Monday 00:00 to the next Monday 00:00, Central time.
	from := time.Date(2026, 11, 23, 0, 0, 0, 0, central)
	to := from.AddDate(0, 0, 7)

	at := func(id int64, when time.Time) {
		if _, err := db.Exec(`UPDATE irrigation_cycles SET started_at = ? WHERE id = ?`, when.UTC(), id); err != nil {
			t.Fatal(err)
		}
	}
	add := func(when time.Time, src *string, pump *int, result string) {
		id, err := cycles.Insert(CycleStart{ZoneID: z.ID, RequestedSeconds: 900, TriggerType: "moisture_threshold", TriggerSource: src})
		if err != nil {
			t.Fatal(err)
		}
		if err := cycles.Finish(id, pump, result, nil, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		at(id, when)
	}
	add(from.Add(9*time.Hour), nil, secs(900), CycleComplete)                      // counts
	add(from.Add(3*24*time.Hour), nil, secs(600), CycleAborted)                    // ran the pump: counts
	add(from.Add(9*time.Hour+time.Hour), str(SourcePurge), secs(0), CycleComplete) // purge
	add(from.Add(2*24*time.Hour), str(SourceDrain), secs(0), CycleComplete)        // drain
	add(from.Add(4*24*time.Hour), nil, nil, CycleLockedOut)                        // refused
	add(from.Add(-time.Minute), nil, secs(900), CycleComplete)                     // before the week
	add(to, nil, secs(900), CycleComplete)                                         // the next week

	agg := func(hour time.Time, lo, hi float64) {
		if _, err := db.Exec(`INSERT INTO sensor_hourly_aggregates
			(sensor_key, hour_start, min_value, max_value, avg_value, sample_count, unit)
			VALUES (?, ?, ?, ?, ?, 1, '%')`, probe, hour.UTC(), lo, hi, (lo+hi)/2); err != nil {
			t.Fatal(err)
		}
	}
	agg(from.Add(time.Hour), 31, 40)
	agg(from.Add(50*time.Hour), 28.5, 35)
	agg(from.Add(120*time.Hour), 33, 47.5)
	agg(from.Add(-time.Hour), 5, 95) // outside the week

	c, err := NewBatchRepo(db).Conditions("zone_1", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if c.Waterings != 2 {
		t.Errorf("waterings = %d, want 2", c.Waterings)
	}
	if c.MoistureLow == nil || *c.MoistureLow != 28.5 || c.MoistureHigh == nil || *c.MoistureHigh != 47.5 {
		t.Errorf("moisture range = %v..%v, want 28.5..47.5", c.MoistureLow, c.MoistureHigh)
	}

	empty, err := NewBatchRepo(db).Conditions("zone_9", from, to)
	if err != nil || empty.Waterings != 0 || empty.MoistureLow != nil {
		t.Errorf("unknown shelf = %+v, %v; want zero conditions", empty, err)
	}
}
