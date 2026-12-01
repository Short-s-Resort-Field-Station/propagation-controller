package irrigation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

type fixture struct {
	engine   *Engine
	mgr      *devices.Manager
	sup      *safety.Supervisor
	zones    *storage.ZoneRepo
	cycles   *storage.CycleRepo
	readings *storage.ReadingRepo
	events   *storage.EventRepo
	resID    int64
	ctx      context.Context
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

	deviceRepo := storage.NewDeviceRepo(db)
	readings := storage.NewReadingRepo(db)
	settings := storage.NewSettingsRepo(db)
	eventRepo := storage.NewEventRepo(db)
	eventLog := eventlog.New(zerolog.Nop(), eventRepo, nil)

	mgr := devices.NewManager(devices.Deps{Controller: relay.NewMock(), Driver: "mock", Actions: storage.NewRelayActionRepo(db), Devices: deviceRepo, Events: eventLog, Simulation: true})
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("manager start: %v", err)
	}

	deviceRepo.Upsert(storage.Device{DeviceKey: "reservoir_level", Name: "Reservoir", Type: "reservoir_sensor", Driver: "generic_modbus", ConfigJSON: "{}", Status: "simulated"})
	dev, _ := deviceRepo.GetByKey("reservoir_level")

	cfg := safety.DefaultConfig()
	cfg.SensorStaleAfterSeconds = 3600
	body, _ := json.Marshal(cfg)
	settings.Set("safety", string(body))

	sup := safety.NewSupervisor(safety.Deps{Manager: mgr, Readings: readings, Settings: settings, Events: eventLog, Log: zerolog.Nop(), Interval: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("supervisor start: %v", err)
	}

	zones := storage.NewZoneRepo(db)
	cycles := storage.NewCycleRepo(db)
	engine := NewEngine(EngineDeps{Manager: mgr, Safety: sup, Zones: zones, Cycles: cycles, Readings: readings, Events: eventLog, Log: zerolog.Nop(), ReservoirSensorKey: "reservoir_level_level", Hub: nil})
	if err := engine.SeedDefaults(); err != nil {
		t.Fatalf("seed zones: %v", err)
	}
	// The ebb-and-flow default drain (5 min) would make every generic cycle
	// test wait out the drain phase. Reset seeded zones to zero drain here;
	// the drain phase itself is exercised by TestDrainPhaseHoldsValveOpen.
	for _, zk := range []string{"zone_1", "zone_2", "zone_3"} {
		z, err := zones.GetByKey(zk)
		if err != nil || z == nil {
			continue
		}
		var zc ZoneConfig
		_ = json.Unmarshal([]byte(z.ConfigJSON), &zc)
		zc.DrainSeconds = 0
		b, _ := json.Marshal(zc)
		z.ConfigJSON = string(b)
		if err := zones.Update(*z); err != nil {
			t.Fatalf("reset zone drain: %v", err)
		}
	}
	// Same wiring as cmd/propagationd: e-stop aborts the engine (audit 2.6).
	sup.OnEmergencyStop(func(ctx context.Context) { engine.StopAll(ctx, "safety_supervisor") })
	engine.Start(ctx)

	f := &fixture{engine: engine, mgr: mgr, sup: sup, zones: zones, cycles: cycles,
		readings: readings, events: eventRepo, resID: dev.ID, ctx: ctx}
	f.insertLevel(t, 80)
	return f
}

func (f *fixture) insertLevel(t *testing.T, value float64) {
	t.Helper()
	err := f.readings.InsertBatch(f.resID, []storage.ReadingInsert{
		{SensorKey: "reservoir_level_level", Value: value, Unit: "%", Quality: "good", ReadAt: time.Now()},
	})
	if err != nil {
		t.Fatalf("insert level: %v", err)
	}
}

func (f *fixture) waitCycleResult(t *testing.T, zoneKey, want string, timeout time.Duration) storage.Cycle {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		cycles, err := f.cycles.List(zoneKey, 1)
		if err != nil {
			t.Fatalf("list cycles: %v", err)
		}
		if len(cycles) > 0 && cycles[0].Result == want {
			return cycles[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	cycles, _ := f.cycles.List(zoneKey, 1)
	if len(cycles) > 0 {
		t.Fatalf("zone %s: last cycle result %q, want %q", zoneKey, cycles[0].Result, want)
	}
	t.Fatalf("zone %s: no cycle recorded", zoneKey)
	return storage.Cycle{}
}

func (f *fixture) setDrain(t *testing.T, zoneKey string, drainSeconds int) {
	t.Helper()
	z, _ := f.zones.GetByKey(zoneKey)
	cfg, _ := json.Marshal(ZoneConfig{DefaultRunSeconds: 60, DrainSeconds: drainSeconds})
	z.ConfigJSON = string(cfg)
	if err := f.zones.Update(*z); err != nil {
		t.Fatalf("update zone: %v", err)
	}
}

func (f *fixture) waitState(t *testing.T, zoneKey, state string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if st := f.engine.Status(); st.Active != nil && st.Active.ZoneKey == zoneKey && st.Active.State == state {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("zone %s never reached state %q", zoneKey, state)
}

// waitIdle waits until no cycle is active. A cycle's result is written just
// before the engine clears it, so a test that acts on an idle shelf waits
// for this after waitCycleResult.
func (f *fixture) waitIdle(t *testing.T, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if f.engine.Status().Active == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("engine never went idle")
}

// waitPumpLocked waits until the supervisor refuses the pump.
func (f *fixture) waitPumpLocked(t *testing.T, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if f.sup.Authorize(devices.PumpChannel, relay.On) != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("pump never locked out")
}

func (f *fixture) hasEvent(t *testing.T, eventType string) bool {
	t.Helper()
	list, err := f.events.List(storage.EventFilter{EventType: eventType, Limit: 10})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	return len(list) > 0
}

func (f *fixture) relayState(t *testing.T, ch int) relay.State {
	t.Helper()
	info, err := f.mgr.GetRelay(context.Background(), ch)
	if err != nil {
		t.Fatalf("get relay %d: %v", ch, err)
	}
	return info.State
}

func TestManualRunCompletesAndLogsCycle(t *testing.T) {
	f := newFixture(t)
	pos, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 1, TriggerType: "manual_web"})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if pos != 1 {
		t.Errorf("position = %d, want 1", pos)
	}
	cycle := f.waitCycleResult(t, "zone_1", ResultComplete, 5*time.Second)
	if cycle.ReservoirLevelStart == nil || *cycle.ReservoirLevelStart != 80 {
		t.Errorf("reservoir start not recorded: %+v", cycle.ReservoirLevelStart)
	}
	if f.relayState(t, devices.PumpChannel) != relay.Off {
		t.Error("pump still on after cycle")
	}
	if f.relayState(t, 3) != relay.Off {
		t.Error("valve still open after cycle")
	}
}

// The core requirement: two shelves must NEVER flood at the same time.
func TestQueueNeverRunsTwoZonesAtOnce(t *testing.T) {
	f := newFixture(t)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 1, TriggerType: "manual_web"}); err != nil {
		t.Fatalf("enqueue zone_1: %v", err)
	}
	pos, err := f.engine.Enqueue(Request{ZoneKey: "zone_2", DurationSeconds: 1, TriggerType: "manual_web"})
	if err != nil {
		t.Fatalf("enqueue zone_2: %v", err)
	}
	if pos < 1 {
		t.Errorf("zone_2 queue position = %d", pos)
	}

	// Watch valve channels 1 and 2 continuously until both cycles finish.
	done := make(chan struct{})
	violations := 0
	go func() {
		defer close(done)
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			s3 := f.relayState(t, 1)
			s4 := f.relayState(t, 2)
			if s3 == relay.On && s4 == relay.On {
				violations++
			}
			cycles, _ := f.cycles.List("zone_2", 1)
			if len(cycles) > 0 && cycles[0].Result == ResultComplete {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	<-done

	if violations > 0 {
		t.Fatalf("both valves were open simultaneously %d times", violations)
	}
	f.waitCycleResult(t, "zone_1", ResultComplete, time.Second)
	c2 := f.waitCycleResult(t, "zone_2", ResultComplete, time.Second)
	c1 := f.waitCycleResult(t, "zone_1", ResultComplete, time.Second)
	if c1.EndedAt == nil || c2.StartedAt.Before(*c1.EndedAt) {
		t.Errorf("zone_2 started (%v) before zone_1 ended (%v)", c2.StartedAt, c1.EndedAt)
	}
}

func TestDuplicateEnqueueRejected(t *testing.T) {
	f := newFixture(t)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 2, TriggerType: "manual_web"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 2, TriggerType: "manual_web"}); err == nil {
		t.Error("duplicate enqueue should be rejected")
	}
	f.engine.StopAll(context.Background(), "test")
}

func TestStopAbortsActiveCycle(t *testing.T) {
	f := newFixture(t)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 60, TriggerType: "manual_web"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	// Wait until it is actually flooding.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := f.engine.Status(); st.Active != nil && st.Active.State == StateFlooding {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := f.engine.Stop(context.Background(), "zone_1", "manual_touch"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	cycle := f.waitCycleResult(t, "zone_1", ResultAborted, 5*time.Second)
	if cycle.AbortReason == nil || *cycle.AbortReason == "" {
		t.Error("abort reason missing")
	}
	if f.relayState(t, devices.PumpChannel) != relay.Off || f.relayState(t, 3) != relay.Off {
		t.Error("pump/valve not off after abort")
	}
}

func TestEstopAbortsMidFlood(t *testing.T) {
	f := newFixture(t)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 60, TriggerType: "manual_web"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := f.engine.Status(); st.Active != nil && st.Active.State == StateFlooding {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.sup.EmergencyStop(context.Background(), "manual_touch", "test")
	cycle := f.waitCycleResult(t, "zone_1", ResultAborted, 5*time.Second)
	if cycle.AbortReason == nil {
		t.Fatal("abort reason missing")
	}
	if f.relayState(t, devices.PumpChannel) != relay.Off || f.relayState(t, 3) != relay.Off {
		t.Error("pump/valve not off after estop abort")
	}
	f.sup.Reset(context.Background(), "test")
}

func TestEnqueueRejectedDuringEstop(t *testing.T) {
	f := newFixture(t)
	f.sup.EmergencyStop(context.Background(), "manual_web", "test")
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 5, TriggerType: "manual_web"}); err == nil {
		t.Error("enqueue should fail during estop")
	}
	f.sup.Reset(context.Background(), "test")
}

// TestDrainOnlyDurationCapped (audit 2.7): a drain request cannot hold a
// valve open (and block every other shelf) for days.
func TestDrainOnlyDurationCapped(t *testing.T) {
	f := newFixture(t)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DrainOnly: true, DurationSeconds: 999999, TriggerType: "manual_touch"}); err == nil {
		t.Fatal("oversized drain accepted")
	}
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DrainOnly: true, DurationSeconds: -5, TriggerType: "manual_touch"}); err == nil {
		t.Fatal("negative drain accepted")
	}
}

// TestRestartDrainsInterruptedShelf (Austin, 2026-11-11): a cycle left
// "running" by a crash or power loss means a tray that may be full. On start
// the engine closes the record and drains that shelf — valve only, no pump.
func TestRestartDrainsInterruptedShelf(t *testing.T) {
	f := newFixture(t)
	f.setDrain(t, "zone_2", 1)
	z, _ := f.zones.GetByKey("zone_2")
	if _, err := f.cycles.Insert(storage.CycleStart{ZoneID: z.ID, RequestedSeconds: 420, TriggerType: "moisture"}); err != nil {
		t.Fatalf("insert running cycle: %v", err)
	}
	// A second engine on the same store stands in for the restarted daemon.
	restarted := NewEngine(EngineDeps{Manager: f.mgr, Safety: f.sup, Zones: f.zones, Cycles: f.cycles, Readings: f.readings, Events: eventlog.New(zerolog.Nop(), f.events, nil), Log: zerolog.Nop(), ReservoirSensorKey: "reservoir_level_level", Hub: nil})
	restarted.Start(f.ctx)

	sawValve := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f.relayState(t, devices.PumpChannel) == relay.On {
			t.Fatal("pump ran during the recovery drain")
		}
		if f.relayState(t, 2) == relay.On {
			sawValve = true
		}
		cycles, _ := f.cycles.List("zone_2", 2)
		if sawValve && len(cycles) == 2 && cycles[0].Result == ResultComplete {
			if cycles[0].TriggerSource == nil || *cycles[0].TriggerSource != "drain" {
				t.Errorf("recovery cycle tagged %v", cycles[0].TriggerSource)
			}
			if cycles[1].Result != ResultAborted {
				t.Errorf("interrupted cycle result = %q", cycles[1].Result)
			}
			if !f.hasEvent(t, "irrigation_recovery_drain") {
				t.Error("expected irrigation_recovery_drain event")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("recovery drain never completed (valve opened: %v)", sawValve)
}

// Every seeded shelf links to its own probe (2026-11-13): a shelf without a
// soil_sensor_key shows as unmetered on every face, which is how the
// simulator ended up with two dial-less gauges.
func TestSeedDefaultsLinksEveryShelfToItsOwnProbe(t *testing.T) {
	f := newFixture(t)
	for _, n := range []string{"1", "2", "3"} {
		z, err := f.zones.GetByKey("zone_" + n)
		if err != nil || z == nil {
			t.Fatalf("zone_%s missing after seed: %v", n, err)
		}
		want := "soil_zone_" + n + "_moisture"
		if z.SoilSensorKey == nil || *z.SoilSensorKey != want {
			t.Errorf("zone_%s soil_sensor_key = %v, want %q", n, z.SoilSensorKey, want)
		}
	}
}
