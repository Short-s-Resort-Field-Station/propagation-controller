package automation

import (
	"testing"
	"time"

	"propagation-controller/internal/storage"
)

// A moisture-triggered watering that did not finish (reservoir ran low, a
// stop, a fault) put no water on the shelf. The rule must try again once the
// cause can have cleared, not wait for ever for a recovery that cannot come.
func TestUnfinishedWateringIsTriedAgain(t *testing.T) {
	f := newFixture(t)
	recovered := 34.0
	f.seedRule(t, func(r *storage.MoistureRule) {
		r.RecoveredAbove = &recovered
		r.MinimumIntervalMinutes = 0
		r.MaxCyclesPerDay = nil
	})

	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 1, 5*time.Second)
	if _, err := f.db.Exec(`UPDATE irrigation_cycles SET result = ?`, storage.CycleAborted); err != nil {
		t.Fatal(err)
	}

	// Minutes later, still dry: too soon to try again.
	f.now = f.now.Add(2 * time.Minute)
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	f.requireNoSoak(t)
	if cycles, _ := f.cycles.List("zone_1", 50); len(cycles) != 1 {
		t.Fatalf("retried %d times within minutes of an aborted watering", len(cycles)-1)
	}

	// Past the wait: the shelf is watered again.
	f.now = f.now.Add(retryAfterUnfinished)
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	// The first cycle was marked aborted above, so count every cycle, not
	// only completed ones.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cycles, _ := f.cycles.List("zone_1", 50); len(cycles) == 2 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the shelf was not watered again after its first watering was aborted")
}

// A watering that completed keeps the hysteresis for hours, then lets the
// rule water again if the probe still reads dry.
func TestCompletedWateringHoldsThenAllowsAnother(t *testing.T) {
	f := newFixture(t)
	recovered := 34.0
	f.seedRule(t, func(r *storage.MoistureRule) {
		r.RecoveredAbove = &recovered
		r.MinimumIntervalMinutes = 0
		r.MaxCyclesPerDay = nil
	})

	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 1, 5*time.Second)

	f.now = f.now.Add(time.Hour)
	f.insertReading(t, "soil_zone_1_moisture", 25, f.now)
	f.svc.Tick()
	f.requireNoSoak(t)
	if cycles, _ := f.cycles.List("zone_1", 50); len(cycles) != 1 {
		t.Fatalf("watered again an hour after a completed watering: %d cycles", len(cycles))
	}

	f.now = f.now.Add(retryAfterNotRecovered)
	f.insertReading(t, "soil_zone_1_moisture", 25, f.now)
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 2, 5*time.Second)
}
