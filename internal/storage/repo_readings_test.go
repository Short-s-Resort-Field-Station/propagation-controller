package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestBucketedSummarisesRawReadings(t *testing.T) {
	db := openTestDB(t)
	repo := NewReadingRepo(db)
	devices := NewDeviceRepo(db)
	if err := devices.Upsert(Device{DeviceKey: "probe", Name: "Probe", Type: "soil_sensor", Driver: "generic_modbus", ConfigJSON: "{}", Status: "simulated"}); err != nil {
		t.Fatalf("device: %v", err)
	}
	dev, _ := devices.GetByKey("probe")
	base := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	var ins []ReadingInsert
	for i := 0; i < 60; i++ { // one reading a minute for an hour
		ins = append(ins, ReadingInsert{SensorKey: "k", Value: float64(i), Unit: "%", Quality: "good", ReadAt: base.Add(time.Duration(i) * time.Minute)})
	}
	if err := repo.InsertBatch(dev.ID, ins); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, err := repo.Bucketed("k", base, base.Add(time.Hour), 15*time.Minute)
	if err != nil {
		t.Fatalf("bucketed: %v", err)
	}
	if len(got) != 4 {
		t.Fatalf("buckets = %d, want 4", len(got))
	}
	b := got[1]
	if !b.HourStart.Equal(base.Add(15*time.Minute)) || b.SampleCount != 15 || *b.MinValue != 15 || *b.MaxValue != 29 || *b.AvgValue != 22 {
		t.Errorf("bucket 2 = start %v n %d min %v max %v avg %v", b.HourStart, b.SampleCount, *b.MinValue, *b.MaxValue, *b.AvgValue)
	}
}

// Readings taken with a probe in air are flagged (with the probe's other
// channels and a settle window) and left out of buckets and hourly averages.
func TestOutOfMediaReadingsExcluded(t *testing.T) {
	db := openTestDB(t)
	repo := NewReadingRepo(db)
	aggs := NewAggregateRepo(db)
	devices := NewDeviceRepo(db)
	devices.Upsert(Device{DeviceKey: "soil_zone_1", Name: "Probe", Type: "soil_sensor", Driver: "generic_modbus", ConfigJSON: "{}", Status: "simulated"})
	dev, _ := devices.GetByKey("soil_zone_1")
	base := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	var ins []ReadingInsert
	// Minutes 10–16 are flagged out of media (5 in air, 2 settling), as the
	// sensor service stores them; the rest read 20 %.
	for i := 0; i < 30; i++ {
		m, ec, q := 20.0, 400.0, "good"
		if i >= 10 && i < 15 {
			m, ec = 0, 0
		}
		if i >= 10 && i < 17 {
			q = QualityOutOfMedia
		}
		at := base.Add(time.Duration(i) * time.Minute)
		ins = append(ins,
			ReadingInsert{SensorKey: "soil_zone_1_moisture", Value: m, Unit: "%", Quality: q, ReadAt: at},
			ReadingInsert{SensorKey: "soil_zone_1_ec", Value: ec, Unit: "uS/cm", Quality: q, ReadAt: at.Add(100 * time.Millisecond)})
	}
	if err := repo.InsertBatch(dev.ID, ins); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := aggs.AggregateRange(base, base.Add(time.Hour)); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	for key, want := range map[string]float64{"soil_zone_1_moisture": 20, "soil_zone_1_ec": 400} {
		list, _ := aggs.List(key, nil, nil, 10)
		if len(list) != 1 || *list[0].AvgValue != want || *list[0].MinValue != want || list[0].SampleCount != 23 {
			t.Errorf("%s hourly = %+v", key, list)
		}
		b, _ := repo.Bucketed(key, base, base.Add(time.Hour), 5*time.Minute)
		for _, x := range b {
			if *x.MinValue != want {
				t.Errorf("%s bucket %v min %v", key, x.HourStart, *x.MinValue)
			}
		}
	}
}

// The aggregation pass shares the single DB connection with the relay and
// safety paths, so it must stay fast at realistic table sizes (2026-11-11:
// a slow pass tripped relay_controller_unreachable and a watchdog restart).
func TestAggregateRangeStaysFast(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	db := openTestDB(t)
	repo := NewReadingRepo(db)
	aggs := NewAggregateRepo(db)
	devices := NewDeviceRepo(db)
	devices.Upsert(Device{DeviceKey: "soil_zone_1", Name: "Probe", Type: "soil_sensor", Driver: "generic_modbus", ConfigJSON: "{}", Status: "simulated"})
	dev, _ := devices.GetByKey("soil_zone_1")
	base := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Hour)
	keys := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
	for h := 0; h < 48; h++ { // 11 keys, one reading every 10 s, two days
		var ins []ReadingInsert
		for s := 0; s < 360; s++ {
			at := base.Add(time.Duration(h)*time.Hour + time.Duration(s)*10*time.Second)
			for _, k := range keys {
				ins = append(ins, ReadingInsert{SensorKey: k, Value: 20, Unit: "%", Quality: "good", ReadAt: at})
			}
		}
		if err := repo.InsertBatch(dev.ID, ins); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	for i := 0; i < 2; i++ {
		start := time.Now()
		if _, err := aggs.AggregateRange(base, base.Add(49*time.Hour)); err != nil {
			t.Fatalf("aggregate: %v", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("pass %d took %s, want under 2s", i+1, d)
		} else {
			t.Logf("pass %d: %s", i+1, d)
		}
	}
}
