package irrigation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// lastEventUser is the user detail on the newest event of a type ("" if
// none or no such event).
func (f *fixture) lastEventUser(t *testing.T, typ string) (string, bool) {
	t.Helper()
	evs, err := f.events.List(storage.EventFilter{EventType: typ, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		return "", false
	}
	if evs[0].DetailsJSON == nil {
		return "", true
	}
	var d map[string]any
	json.Unmarshal([]byte(*evs[0].DetailsJSON), &d)
	u, _ := d[eventlog.DetailUser].(string)
	return u, true
}

// The person who asked for a run is on the cycle; the person who stopped it
// is on the stop events. Neither replaces the screen label.
func TestStopRecordsWhoStopped(t *testing.T) {
	f := newFixture(t)
	f.setDrain(t, "zone_1", 0)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 60, TriggerType: "manual_web", RequestedBy: "alice"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	f.waitState(t, "zone_1", StateFlooding, 3*time.Second)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_2", DurationSeconds: 60, TriggerType: "manual_web", RequestedBy: "alice"}); err != nil {
		t.Fatalf("enqueue zone_2: %v", err)
	}
	if u, _ := f.lastEventUser(t, "irrigation_queued"); u != "alice" {
		t.Errorf("irrigation_queued user = %q, want alice", u)
	}

	bob := devices.WithRequester(context.Background(), "bob")
	if err := f.engine.Stop(bob, "zone_2", "manual_touch"); err != nil {
		t.Fatalf("dequeue: %v", err)
	}
	if u, _ := f.lastEventUser(t, "irrigation_dequeued"); u != "bob" {
		t.Errorf("irrigation_dequeued user = %q, want bob", u)
	}
	if err := f.engine.Stop(bob, "zone_1", "manual_touch"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	cycle := f.waitCycleResult(t, "zone_1", ResultAborted, 5*time.Second)
	if cycle.RequestedBy == nil || *cycle.RequestedBy != "alice" || cycle.TriggerType != "manual_web" {
		t.Errorf("cycle requested_by=%v trigger=%q, want alice / manual_web", cycle.RequestedBy, cycle.TriggerType)
	}
	if u, _ := f.lastEventUser(t, eventlog.EventCyclePrefix+ResultAborted); u != "bob" {
		t.Errorf("aborted event user = %q, want bob", u)
	}
}

// A stop nobody asked for (the supervisor's e-stop hook with no person, a
// shutdown) records no user; an e-stop someone pressed passes them through
// the hook to the engine's stop-all event.
func TestStopAllUserFromContext(t *testing.T) {
	f := newFixture(t)
	if _, err := f.engine.Enqueue(Request{ZoneKey: "zone_1", DurationSeconds: 60, TriggerType: storage.TriggerSchedule}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	f.waitState(t, "zone_1", StateFlooding, 3*time.Second)
	f.sup.EmergencyStop(devices.WithRequester(context.Background(), "carol"), "manual_web", "test")
	cycle := f.waitCycleResult(t, "zone_1", ResultAborted, 5*time.Second)
	if cycle.RequestedBy != nil {
		t.Errorf("scheduled cycle requested_by = %q, want NULL", *cycle.RequestedBy)
	}
	if u, ok := f.lastEventUser(t, "irrigation_stop_all"); !ok || u != "carol" {
		t.Errorf("irrigation_stop_all user = %q (found %v), want carol", u, ok)
	}
	if u, _ := f.lastEventUser(t, "emergency_stop"); u != "carol" {
		t.Errorf("emergency_stop user = %q, want carol", u)
	}
	if err := f.sup.Reset(context.Background(), "api"); err != nil {
		t.Fatal(err)
	}
	if u, ok := f.lastEventUser(t, "emergency_stop_reset"); !ok || u != "" {
		t.Errorf("reset with no person: user = %q (found %v), want none", u, ok)
	}
}
