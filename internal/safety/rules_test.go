package safety

import (
	"context"
	"testing"
	"time"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
)

// The rule tests drive tick by hand (newManualFixture) so each assertion
// sees exactly the passes it asked for.

func hasLockout(f *fixture, key string) bool {
	for _, lo := range f.sup.Status(context.Background()).Lockouts {
		if lo.Key == key {
			return true
		}
	}
	return false
}

func TestSetLockoutIsIdempotent(t *testing.T) {
	f := newManualFixture(t, testConfig(), relay.NewMock())
	f.sup.setLockout(LockoutPumpNoFlow, "no flow", true)
	f.sup.setLockout(LockoutPumpNoFlow, "no flow again", true)
	if n := f.countEvents(t, eventlog.EventSafetyLockout); n != 1 {
		t.Fatalf("lockout event logged %d times, want once", n)
	}
	for _, lo := range f.sup.Status(context.Background()).Lockouts {
		if lo.Key == LockoutPumpNoFlow && lo.Reason != "no flow" {
			t.Errorf("a repeat set rewrote the reason to %q", lo.Reason)
		}
	}
}

func TestClearAutoLockoutLeavesManualLockouts(t *testing.T) {
	f := newManualFixture(t, testConfig(), relay.NewMock())
	f.sup.setLockout(LockoutPumpMaxRuntime, "manual", false)
	f.sup.clearAutoLockout(LockoutPumpMaxRuntime)
	if !hasLockout(f, LockoutPumpMaxRuntime) {
		t.Fatal("clearAutoLockout removed a manual lockout")
	}
	if n := f.countEvents(t, eventlog.EventSafetyLockoutClear); n != 0 {
		t.Errorf("clear event logged %d times for a lockout that stayed", n)
	}

	f.sup.setLockout(LockoutReservoirLow, "auto", true)
	f.sup.clearAutoLockout(LockoutReservoirLow)
	if hasLockout(f, LockoutReservoirLow) {
		t.Fatal("auto lockout not cleared")
	}
	if n := f.countEvents(t, eventlog.EventSafetyLockoutClear); n != 1 {
		t.Errorf("clear event logged %d times, want once", n)
	}
}

func TestOfflineRuleDisabledClearsOfflineLockout(t *testing.T) {
	cfg := testConfig() // ReservoirOfflineLockout is false
	f := newManualFixture(t, cfg, relay.NewMock())
	f.sup.setLockout(LockoutReservoirOffline, "left over", true)
	f.tick(1) // no reading at all
	if hasLockout(f, LockoutReservoirOffline) {
		t.Error("offline lockout kept with the rule turned off")
	}
}

func TestStaleReadingDoesNotTripLowLevel(t *testing.T) {
	cfg := testConfig()
	cfg.SensorStaleAfterSeconds = 1
	f := newManualFixture(t, cfg, relay.NewMock())
	f.insertLevel(t, 5, time.Now().Add(-time.Hour))
	f.tick(1)
	if hasLockout(f, LockoutReservoirLow) {
		t.Error("a stale low reading set the low-level lockout")
	}
}

func TestLockoutForcesRunningPumpOffInOneTick(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPumpRuntimeSeconds = 3600
	f := newManualFixture(t, cfg, relay.NewMock())
	ctx := context.Background()
	f.insertLevel(t, 80, time.Now())
	f.sup.setLockout(LockoutPumpNoFlow, "no flow", false)
	f.mgr.SetRelay(ctx, devices.PumpChannel, relay.On, "manual_web", "bypass", 0)
	f.tick(1)
	if info, _ := f.mgr.GetRelay(ctx, devices.PumpChannel); info.State != relay.Off {
		t.Fatal("pump left on under an active lockout")
	}
	if f.countEvents(t, "pump_forced_off") != 1 {
		t.Error("forced-off not logged")
	}
}

func TestPumpRuntimeWindowOpensOnFirstTick(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPumpRuntimeSeconds = 3600
	f := newManualFixture(t, cfg, relay.NewMock())
	ctx := context.Background()
	f.insertLevel(t, 80, time.Now())
	f.sup.SetPumpExpected(true)
	f.mgr.SetRelay(ctx, devices.PumpChannel, relay.On, "system", "cycle", 0)
	f.tick(3)
	if hasLockout(f, LockoutPumpMaxRuntime) {
		t.Fatal("max-runtime lockout set well inside the limit")
	}
	if info, _ := f.mgr.GetRelay(ctx, devices.PumpChannel); info.State != relay.On {
		t.Fatal("pump stopped inside the runtime limit")
	}
	f.mgr.SetRelay(ctx, devices.PumpChannel, relay.Off, "system", "done", 0)
	f.tick(1)
	if f.sup.Status(ctx).Pump.Running {
		t.Error("runtime window still open after the pump went off")
	}
	f.sup.SetPumpExpected(false)
}
