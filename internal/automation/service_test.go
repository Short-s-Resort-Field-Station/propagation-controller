package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

type fixture struct {
	svc      *Service
	engine   *irrigation.Engine
	cycles   *storage.CycleRepo
	zones    *storage.ZoneRepo
	rules    *storage.MoistureRuleRepo
	readings *storage.ReadingRepo
	events   *storage.EventRepo
	resID    int64
	now      time.Time
	db       *sql.DB
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	eventRepo := storage.NewEventRepo(db)
	eventLog := eventlog.New(zerolog.Nop(), eventRepo, nil)
	deviceRepo := storage.NewDeviceRepo(db)
	readings := storage.NewReadingRepo(db)
	settings := storage.NewSettingsRepo(db)

	mgr := devices.NewManager(devices.Deps{Controller: relay.NewMock(), Driver: "mock", Actions: storage.NewRelayActionRepo(db), Devices: deviceRepo, Events: eventLog, Simulation: true})
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("manager start: %v", err)
	}
	deviceRepo.Upsert(storage.Device{DeviceKey: "reservoir_level", Name: "Reservoir", Type: "reservoir_sensor", Driver: "generic_modbus", ConfigJSON: "{}", Status: "simulated"})
	dev, _ := deviceRepo.GetByKey("reservoir_level")

	cfg := safety.DefaultConfig()
	cfg.SensorStaleAfterSeconds = 24 * 3600
	body, _ := json.Marshal(cfg)
	settings.Set("safety", string(body))
	sup := safety.NewSupervisor(safety.Deps{Manager: mgr, Readings: readings, Settings: settings, Events: eventLog, Log: zerolog.Nop(), Interval: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sup.Start(ctx)

	zones := storage.NewZoneRepo(db)
	cycles := storage.NewCycleRepo(db)
	engine := irrigation.NewEngine(irrigation.EngineDeps{Manager: mgr, Safety: sup, Zones: zones, Moisture: storage.NewMoistureRuleRepo(db), Cycles: cycles, Readings: readings, Events: eventLog, Log: zerolog.Nop(), ReservoirSensorKey: "reservoir_level_level", Hub: nil})
	if err := engine.SeedDefaults(); err != nil {
		t.Fatalf("seed zones: %v", err)
	}
	// Zero the ebb-and-flow default drain so automation cycles complete within
	// the test window (the drain phase is covered in the irrigation package).
	for _, zk := range []string{"zone_1", "zone_2", "zone_3"} {
		z, err := zones.GetByKey(zk)
		if err != nil || z == nil {
			continue
		}
		var zc irrigation.ZoneConfig
		_ = json.Unmarshal([]byte(z.ConfigJSON), &zc)
		zc.DrainSeconds = 0
		b, _ := json.Marshal(zc)
		z.ConfigJSON = string(b)
		if err := zones.Update(*z); err != nil {
			t.Fatalf("reset zone drain: %v", err)
		}
	}
	engine.Start(ctx)

	f := &fixture{db: db,
		engine: engine, cycles: cycles, zones: zones,
		rules: storage.NewMoistureRuleRepo(db), readings: readings, events: eventRepo,
		resID: dev.ID, now: time.Now(),
	}
	// Automation is off until switched on explicitly (fail-safe, audit 2.9).
	if err := settings.Set("automation", `{"enabled":true}`); err != nil {
		t.Fatalf("seed automation setting: %v", err)
	}
	f.svc = NewService(Deps{Engine: engine, Zones: zones, Cycles: cycles, Rules: f.rules, Readings: readings, Schedules: storage.NewScheduleRepo(db), Settings: settings, Events: eventLog, Log: zerolog.Nop(), Interval: time.Hour /* loop not started; Tick() driven */})
	f.svc.SetNowFunc(func() time.Time { return f.now })
	f.svc.mu.Lock()
	f.svc.lastCheck = f.now
	f.svc.mu.Unlock()

	// Healthy reservoir so safety never interferes.
	f.insertReading(t, "reservoir_level_level", 80, f.now)
	return f
}

func (f *fixture) insertReading(t *testing.T, key string, value float64, at time.Time) {
	t.Helper()
	err := f.readings.InsertBatch(f.resID, []storage.ReadingInsert{
		{SensorKey: key, Value: value, Unit: "%", Quality: "good", ReadAt: at},
	})
	if err != nil {
		t.Fatalf("insert reading: %v", err)
	}
}

// insertQualityReading stores one reading with an explicit quality, such as
// storage.QualityOutOfMedia for a probe that was pulled from its pot.
func (f *fixture) insertQualityReading(t *testing.T, key string, value float64, quality string, at time.Time) {
	t.Helper()
	err := f.readings.InsertBatch(f.resID, []storage.ReadingInsert{
		{SensorKey: key, Value: value, Unit: "%", Quality: quality, ReadAt: at},
	})
	if err != nil {
		t.Fatalf("insert reading: %v", err)
	}
}

func (f *fixture) seedRule(t *testing.T, mutate func(*storage.MoistureRule)) {
	t.Helper()
	zone, _ := f.zones.GetByKey("zone_1")
	rule := storage.MoistureRule{
		ZoneID: zone.ID, Enabled: true, SensorKey: "soil_zone_1_moisture",
		TriggerBelow: 28, RunDurationSeconds: 1, MinimumIntervalMinutes: 0,
		SensorOfflineBehavior: "lockout",
	}
	if mutate != nil {
		mutate(&rule)
	}
	if err := f.rules.Upsert(rule); err != nil {
		t.Fatalf("upsert rule: %v", err)
	}
}

func (f *fixture) waitCycles(t *testing.T, zoneKey string, wantCount int, timeout time.Duration) []storage.Cycle {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		cycles, _ := f.cycles.List(zoneKey, 50)
		done := 0
		for _, c := range cycles {
			if c.Result == irrigation.ResultComplete {
				done++
			}
		}
		// Idle as well as complete: the worker clears its active cycle just
		// after the row is marked complete, and a Tick in that gap would see
		// the zone as still running.
		if st := f.engine.Status(); done >= wantCount && st.Active == nil && len(st.Queue) == 0 {
			return cycles
		}
		time.Sleep(25 * time.Millisecond)
	}
	cycles, _ := f.cycles.List(zoneKey, 50)
	t.Fatalf("zone %s: wanted %d complete cycles, have %+v", zoneKey, wantCount, len(cycles))
	return nil
}

// requireNoSoak fails the test if the engine holds a soak, running or queued.
// Tick and Engine.Enqueue are synchronous, and the worker moves a request from
// the queue to active under one lock, so a soak a Tick queued is visible here
// at once; a cycle that already ran to its end shows in the cycle list, which
// every caller checks next.
func (f *fixture) requireNoSoak(t *testing.T) {
	t.Helper()
	if st := f.engine.Status(); st.Active != nil || len(st.Queue) != 0 {
		t.Fatalf("a soak is running or queued: %+v", st)
	}
}

func TestMoistureTriggerEnqueuesCycle(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, nil)
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now) // below 28

	f.svc.Tick()
	cycles := f.waitCycles(t, "zone_1", 1, 5*time.Second)
	if cycles[0].TriggerType != "moisture_threshold" {
		t.Errorf("trigger_type = %q", cycles[0].TriggerType)
	}
	if cycles[0].TriggerSource == nil || *cycles[0].TriggerSource != "soil_zone_1_moisture" {
		t.Errorf("trigger_source = %v", cycles[0].TriggerSource)
	}
}

// Maintenance mode must suspend moisture-triggered watering (pulling probes /
// moving trays shouldn't fire pumps) and resume cleanly when switched off.
func TestMaintenanceModeSuspendsAutomation(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, nil)
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now) // below trigger (28)

	if err := f.svc.settings.Set("maintenance", `{"active":true}`); err != nil {
		t.Fatalf("set maintenance: %v", err)
	}
	f.svc.Tick()
	f.requireNoSoak(t)
	if cycles, _ := f.cycles.List("zone_1", 50); len(cycles) != 0 {
		t.Fatalf("maintenance mode watered anyway: %d cycles", len(cycles))
	}

	// Exit maintenance: the same below-threshold reading now waters.
	if err := f.svc.settings.Set("maintenance", `{"active":false}`); err != nil {
		t.Fatalf("clear maintenance: %v", err)
	}
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 1, 5*time.Second)
}

// A disabled shelf (assignment cleared, or manually disabled) must never be
// watered by automation, and must water again once re-enabled (re-assigned).
func TestDisabledZoneNotWateredByAutomation(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, nil)
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now) // below trigger (28)

	zone, _ := f.zones.GetByKey("zone_1")
	zone.Enabled = false
	if err := f.zones.Update(*zone); err != nil {
		t.Fatalf("disable zone: %v", err)
	}
	f.svc.Tick()
	f.requireNoSoak(t)
	if cycles, _ := f.cycles.List("zone_1", 50); len(cycles) != 0 {
		t.Fatalf("disabled shelf watered anyway: %d cycles", len(cycles))
	}

	zone.Enabled = true
	if err := f.zones.Update(*zone); err != nil {
		t.Fatalf("re-enable zone: %v", err)
	}
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 1, 5*time.Second)
}

func TestHysteresisPreventsRetrigger(t *testing.T) {
	f := newFixture(t)
	recovered := 34.0
	f.seedRule(t, func(r *storage.MoistureRule) { r.RecoveredAbove = &recovered })

	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 1, 5*time.Second)

	// Still below recovery threshold (30 < 34): must NOT retrigger even
	// though it's below trigger... wait, 30 > 28 trigger. Use 25: below both.
	f.insertReading(t, "soil_zone_1_moisture", 25, f.now.Add(time.Second))
	f.svc.Tick()
	f.svc.Tick()
	f.requireNoSoak(t)
	cycles, _ := f.cycles.List("zone_1", 50)
	if len(cycles) != 1 {
		t.Fatalf("retriggered while awaiting recovery: %d cycles", len(cycles))
	}

	// Recover above 34, then drop again → eligible again.
	f.insertReading(t, "soil_zone_1_moisture", 40, f.now.Add(2*time.Second))
	f.svc.Tick() // clears awaiting-recovery
	f.insertReading(t, "soil_zone_1_moisture", 20, f.now.Add(3*time.Second))
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 2, 5*time.Second)
}

func TestMinimumIntervalBlocks(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, func(r *storage.MoistureRule) {
		r.MinimumIntervalMinutes = 240
		r.RecoveredAbove = nil
	})
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 1, 5*time.Second)

	// No hysteresis configured: recovery point equals the trigger, and the
	// reading is still below it, so the zone stays awaiting-recovery... to
	// exercise min-interval specifically, simulate recovery then re-drop.
	f.insertReading(t, "soil_zone_1_moisture", 30, f.now.Add(time.Second))
	f.svc.Tick()
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now.Add(2*time.Second))
	f.svc.Tick()
	f.requireNoSoak(t)
	cycles, _ := f.cycles.List("zone_1", 50)
	if len(cycles) != 1 {
		t.Fatalf("min interval not enforced: %d cycles", len(cycles))
	}
	// Jump the clock past the interval → allowed.
	f.now = f.now.Add(5 * time.Hour)
	f.insertReading(t, "reservoir_level_level", 80, f.now)
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 2, 5*time.Second)
}

func TestSensorOfflineLockout(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, nil)
	// Reading is 2 hours old → stale → lockout behavior blocks, one event.
	f.insertReading(t, "soil_zone_1_moisture", 10, f.now.Add(-2*time.Hour))
	f.svc.Tick()
	f.svc.Tick()
	f.requireNoSoak(t)
	cycles, _ := f.cycles.List("zone_1", 50)
	if len(cycles) != 0 {
		t.Fatalf("stale sensor should not trigger irrigation")
	}
	evs, _ := f.events.List(storage.EventFilter{EventType: "moisture_trigger_blocked"})
	if len(evs) != 1 {
		t.Errorf("expected exactly 1 blocked event (deduped), got %d", len(evs))
	}
}

// TestEnabledFailsSafe (audit 2.9): only an explicit {"enabled": true} turns
// automation on; missing or malformed values read as off.
func TestEnabledFailsSafe(t *testing.T) {
	f := newFixture(t)
	settings := f.svc.settings
	cases := []struct {
		raw  string
		want bool
	}{
		{`{"enabled":true}`, true},
		{`{"enabled":false}`, false},
		{`{"enabled":"true"}`, false},
		{`{}`, false},
		{`garbage`, false},
	}
	for _, c := range cases {
		if err := settings.Set("automation", c.raw); err != nil {
			t.Fatalf("set: %v", err)
		}
		if got := f.svc.Enabled(); got != c.want {
			t.Errorf("Enabled() with %s = %v, want %v", c.raw, got, c.want)
		}
	}
}

// A watering window on the "automation" setting holds a dry shelf until the
// morning; outside the window the trigger is blocked (and logged once), inside
// it the soak enqueues as usual. Schedules and manual runs are not gated.
func TestWateringWindowGatesMoistureTrigger(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, nil)
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now) // below 28

	// Window that excludes "now": starts an hour from now, lasts two hours.
	local := f.now.Local()
	hhmm := func(d time.Duration) string { return local.Add(d).Format("15:04") }
	set := func(start, end string) {
		if err := f.svc.settings.Set("automation",
			`{"enabled":true,"watering_window":{"start":"`+start+`","end":"`+end+`"}}`); err != nil {
			t.Fatalf("set window: %v", err)
		}
	}
	set(hhmm(time.Hour), hhmm(3*time.Hour))
	f.svc.Tick()
	f.requireNoSoak(t)
	if cycles, _ := f.cycles.List("zone_1", 50); len(cycles) != 0 {
		t.Fatalf("outside window: expected no cycles, got %d", len(cycles))
	}
	f.svc.mu.Lock()
	blocked := f.svc.lastBlock["zone_1"]
	f.svc.mu.Unlock()
	if blocked != "outside_window" {
		t.Fatalf("expected outside_window block, got %q", blocked)
	}

	// Window that includes "now" (started an hour ago, ends in two hours).
	set(hhmm(-time.Hour), hhmm(2*time.Hour))
	f.svc.Tick()
	cycles := f.waitCycles(t, "zone_1", 1, 5*time.Second)
	if cycles[0].TriggerType != "moisture_threshold" {
		t.Errorf("trigger_type = %q", cycles[0].TriggerType)
	}
}

// A guard that cannot be read holds the soak: with the cycle history
// unreadable, neither the minimum interval nor the daily limit can be
// checked, so nothing is queued.
func TestUnreadableGuardHoldsTheSoak(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, func(r *storage.MoistureRule) {
		r.MinimumIntervalMinutes = 240
		r.RecoveredAbove = nil
	})
	if _, err := f.db.Exec(`ALTER TABLE irrigation_cycles RENAME TO irrigation_cycles_hidden`); err != nil {
		t.Fatal(err)
	}
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now)
	f.svc.Tick()
	if st := f.engine.Status(); st.Active != nil || len(st.Queue) != 0 {
		t.Fatalf("a soak was queued with its guard unreadable: %+v", st)
	}
	list, _ := f.events.List(storage.EventFilter{EventType: eventlog.EventMoistureBlocked, Limit: 10})
	if len(list) == 0 || !strings.Contains(list[0].Message, "could not be read") {
		t.Fatalf("expected a held event, got %+v", list)
	}
}

// A probe pulled out of its pot reads air. Its reading is far below the
// trigger, but it is stored as out_of_media and must never start a soak; the
// zone logs one probe_out_of_media block instead. Back in media, the same
// dry reading waters as usual.
func TestOutOfMediaReadingDoesNotTrigger(t *testing.T) {
	f := newFixture(t)
	f.seedRule(t, nil)
	f.insertQualityReading(t, "soil_zone_1_moisture", 0.2, storage.QualityOutOfMedia, f.now) // below 28

	f.svc.Tick()
	f.svc.Tick()
	// Enqueue is synchronous inside Tick, so a soak would already show.
	if st := f.engine.Status(); st.Active != nil || len(st.Queue) != 0 {
		t.Fatalf("a probe in air queued a soak: %+v", st)
	}
	if cycles, _ := f.cycles.List("zone_1", 50); len(cycles) != 0 {
		t.Fatalf("a probe in air started %d cycles", len(cycles))
	}
	f.svc.mu.Lock()
	blocked := f.svc.lastBlock["zone_1"]
	awaiting := f.svc.awaitingRecovery["zone_1"]
	f.svc.mu.Unlock()
	if blocked != "probe_out_of_media" {
		t.Errorf("block reason = %q, want probe_out_of_media", blocked)
	}
	if awaiting {
		t.Error("an out-of-media reading armed hysteresis as if it had watered")
	}
	evs, _ := f.events.List(storage.EventFilter{EventType: eventlog.EventMoistureBlocked, Limit: 10})
	if len(evs) != 1 || !strings.Contains(evs[0].Message, "out of its pot") {
		t.Fatalf("want one probe_out_of_media block event over two ticks, got %+v", evs)
	}
	if trig, _ := f.events.List(storage.EventFilter{EventType: eventlog.EventMoistureTrigger, Limit: 10}); len(trig) != 0 {
		t.Errorf("moisture_trigger logged for a probe in air: %+v", trig)
	}

	// Reseated and still dry: the next good reading waters.
	f.insertReading(t, "soil_zone_1_moisture", 22, f.now.Add(time.Second))
	f.svc.Tick()
	f.waitCycles(t, "zone_1", 1, 5*time.Second)
}
