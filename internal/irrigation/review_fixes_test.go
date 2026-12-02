package irrigation

import (
	"testing"
	"time"

	"propagation-controller/internal/devices/relay"
)

// One shelf floods at a time, even when another shelf's valve was opened by
// a raw relay command and left open: the engine closes it before flooding.
func TestFloodClosesAnotherShelfsOpenValve(t *testing.T) {
	f := newFixture(t)
	f.insertLevel(t, 80)
	if _, err := f.mgr.SetRelay(f.ctx, 2, relay.On, "manual_web", "bench check, left open", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 1, TriggerType: "manual_web"}); err != nil {
		t.Fatal(err)
	}
	f.waitCycleResult(t, "zone_1", ResultComplete, 10*time.Second)
	if got := f.relayState(t, 2); got != relay.Off {
		t.Fatalf("shelf 2's valve is %v after shelf 1 flooded; two shelves were open to the pump", got)
	}
	if !f.hasEvent(t, "irrigation_other_valve_closed") {
		t.Error("closing the other valve was not logged")
	}
}
