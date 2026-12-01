package storage

import (
	"testing"
	"time"
)

// aggFixture returns a reading repo, an aggregate repo and a device id.
func aggFixture(t *testing.T) (*ReadingRepo, *AggregateRepo, int64) {
	t.Helper()
	db := openTestDB(t)
	devices := NewDeviceRepo(db)
	if err := devices.Upsert(Device{DeviceKey: "probe", Name: "Probe", Type: "soil_sensor", Driver: "generic_modbus", ConfigJSON: "{}", Status: "simulated"}); err != nil {
		t.Fatalf("device: %v", err)
	}
	dev, err := devices.GetByKey("probe")
	if err != nil || dev == nil {
		t.Fatalf("get device: %v %v", dev, err)
	}
	return NewReadingRepo(db), NewAggregateRepo(db), dev.ID
}

func insertMinutes(t *testing.T, r *ReadingRepo, devID int64, key string, start time.Time, values ...float64) {
	t.Helper()
	var ins []ReadingInsert
	for i, v := range values {
		ins = append(ins, ReadingInsert{SensorKey: key, Value: v, Unit: "%", Quality: "good", ReadAt: start.Add(time.Duration(i) * time.Minute)})
	}
	if err := r.InsertBatch(devID, ins); err != nil {
		t.Fatalf("insert: %v", err)
	}
}

// Readings are bucketed by UTC hour, one row per sensor per hour, with
// min/max/avg/count and the reading unit.
func TestAggregateRangeBucketsByHourAndSensor(t *testing.T) {
	readings, aggs, dev := aggFixture(t)
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	insertMinutes(t, readings, dev, "a", base.Add(5*time.Minute), 10, 20, 30)
	insertMinutes(t, readings, dev, "a", base.Add(time.Hour+5*time.Minute), 40, 50)
	insertMinutes(t, readings, dev, "b", base.Add(5*time.Minute), 1)

	if _, err := aggs.AggregateRange(base, base.Add(2*time.Hour)); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	a, err := aggs.List("a", nil, nil, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(a) != 2 {
		t.Fatalf("a hours = %d, want 2: %+v", len(a), a)
	}
	first := a[0]
	if !first.HourStart.Equal(base) || first.HourStart.Location() != time.UTC {
		t.Errorf("first hour = %v, want %v in UTC", first.HourStart, base)
	}
	if *first.MinValue != 10 || *first.MaxValue != 30 || *first.AvgValue != 20 || first.SampleCount != 3 || first.Unit != "%" {
		t.Errorf("first hour = min %v max %v avg %v n %d unit %q", *first.MinValue, *first.MaxValue, *first.AvgValue, first.SampleCount, first.Unit)
	}
	if !a[1].HourStart.Equal(base.Add(time.Hour)) || *a[1].AvgValue != 45 || a[1].SampleCount != 2 {
		t.Errorf("second hour = %+v", a[1])
	}
	b, _ := aggs.List("b", nil, nil, 0)
	if len(b) != 1 || b[0].SampleCount != 1 {
		t.Errorf("b = %+v", b)
	}
}

// The window is [from, to): a reading exactly at `to` is left out.
func TestAggregateRangeExcludesUpperBound(t *testing.T) {
	readings, aggs, dev := aggFixture(t)
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	insertMinutes(t, readings, dev, "a", base, 5)
	insertMinutes(t, readings, dev, "a", base.Add(time.Hour), 99)
	if _, err := aggs.AggregateRange(base, base.Add(time.Hour)); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	got, _ := aggs.List("a", nil, nil, 0)
	if len(got) != 1 || !got[0].HourStart.Equal(base) {
		t.Fatalf("got %+v, want only the 10:00 hour", got)
	}
}

// Idempotent: re-running over a window that gained samples updates the hour
// in place instead of adding a second row.
func TestAggregateRangeIsIdempotentAndRefreshes(t *testing.T) {
	readings, aggs, dev := aggFixture(t)
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	insertMinutes(t, readings, dev, "a", base, 10, 20)
	for i := 0; i < 2; i++ {
		if _, err := aggs.AggregateRange(base, base.Add(time.Hour)); err != nil {
			t.Fatalf("aggregate %d: %v", i, err)
		}
	}
	got, _ := aggs.List("a", nil, nil, 0)
	if len(got) != 1 || got[0].SampleCount != 2 {
		t.Fatalf("after two passes: %+v", got)
	}
	insertMinutes(t, readings, dev, "a", base.Add(30*time.Minute), 60)
	if _, err := aggs.AggregateRange(base, base.Add(time.Hour)); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	got, _ = aggs.List("a", nil, nil, 0)
	if len(got) != 1 || got[0].SampleCount != 3 || *got[0].MaxValue != 60 || *got[0].AvgValue != 30 {
		t.Fatalf("after refresh: %+v", got)
	}
}

// An hour whose raw readings are all later flagged out of media loses its
// aggregate on the next pass; an hour whose raw rows were pruned keeps it.
func TestAggregateRangeDropsAllOutOfMediaHoursButKeepsPrunedHours(t *testing.T) {
	readings, aggs, dev := aggFixture(t)
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	insertMinutes(t, readings, dev, "a", base, 10, 20)               // 10:00, will be flagged
	insertMinutes(t, readings, dev, "a", base.Add(time.Hour), 30)    // 11:00, stays good
	insertMinutes(t, readings, dev, "a", base.Add(-time.Hour), 7, 8) // 09:00, will be pruned
	if _, err := aggs.AggregateRange(base.Add(-time.Hour), base.Add(2*time.Hour)); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if got, _ := aggs.List("a", nil, nil, 0); len(got) != 3 {
		t.Fatalf("initial hours = %d, want 3", len(got))
	}

	if _, err := readings.db.Exec(`UPDATE sensor_readings SET quality = ? WHERE value IN (10, 20)`, QualityOutOfMedia); err != nil {
		t.Fatalf("flag: %v", err)
	}
	if n, err := readings.DeleteRawBefore(base); err != nil || n != 2 {
		t.Fatalf("prune = %d (%v), want 2", n, err)
	}
	if _, err := aggs.AggregateRange(base.Add(-time.Hour), base.Add(2*time.Hour)); err != nil {
		t.Fatalf("re-aggregate: %v", err)
	}
	got, _ := aggs.List("a", nil, nil, 0)
	if len(got) != 2 {
		t.Fatalf("hours after flag+prune = %+v, want 09:00 and 11:00", got)
	}
	if !got[0].HourStart.Equal(base.Add(-time.Hour)) || *got[0].AvgValue != 7.5 {
		t.Errorf("pruned 09:00 hour = %+v, want kept with avg 7.5", got[0])
	}
	if !got[1].HourStart.Equal(base.Add(time.Hour)) {
		t.Errorf("second hour = %v, want 11:00", got[1].HourStart)
	}
}

// List orders by hour ascending and applies inclusive from/to bounds and the
// limit; a limit out of range falls back to the 720 default.
func TestAggregateListFiltersOrdersAndLimits(t *testing.T) {
	readings, aggs, dev := aggFixture(t)
	base := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	for h := 0; h < 5; h++ {
		insertMinutes(t, readings, dev, "a", base.Add(time.Duration(h)*time.Hour), float64(h))
	}
	if _, err := aggs.AggregateRange(base, base.Add(5*time.Hour)); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	from, to := base.Add(time.Hour), base.Add(3*time.Hour)
	got, err := aggs.List("a", &from, &to, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("from..to = %d rows, want 3 (inclusive)", len(got))
	}
	for i, a := range got {
		if !a.HourStart.Equal(base.Add(time.Duration(i+1) * time.Hour)) {
			t.Errorf("row %d hour = %v", i, a.HourStart)
		}
	}
	if got, _ := aggs.List("a", nil, nil, 2); len(got) != 2 || !got[0].HourStart.Equal(base) {
		t.Errorf("limit 2 = %+v", got)
	}
	if got, _ := aggs.List("a", nil, nil, 100000); len(got) != 5 {
		t.Errorf("oversized limit returned %d rows, want all 5 via default", len(got))
	}
	// A non-UTC bound means the same instant.
	chicago := time.FixedZone("CST", -6*3600)
	fromLocal := base.Add(4 * time.Hour).In(chicago)
	if got, _ := aggs.List("a", &fromLocal, nil, 0); len(got) != 1 {
		t.Errorf("non-UTC from returned %d rows, want 1", len(got))
	}
	if got, _ := aggs.List("missing", nil, nil, 0); got != nil {
		t.Errorf("unknown sensor = %+v, want nil", got)
	}
}

// DeleteRawBefore drops only readings strictly older than the cutoff.
func TestDeleteRawBeforeCutoff(t *testing.T) {
	readings, _, dev := aggFixture(t)
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	insertMinutes(t, readings, dev, "a", base, 1, 2, 3, 4)
	n, err := readings.DeleteRawBefore(base.Add(2 * time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("deleted %d (%v), want 2", n, err)
	}
	var left int
	readings.db.QueryRow(`SELECT COUNT(*) FROM sensor_readings`).Scan(&left)
	if left != 2 {
		t.Errorf("left %d rows, want 2", left)
	}
}
