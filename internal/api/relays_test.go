package api

import (
	"net/http"
	"testing"

	"propagation-controller/internal/irrigation"
)

// TestPumpOnRequiresBoundedTimeout (audit 2.4): a raw pump-on without a
// 1..60 s timeout is refused.
func TestPumpOnRequiresBoundedTimeout(t *testing.T) {
	_, h := newGuardServer(t)
	for _, body := range []string{`{"state":"on"}`, `{"state":"on","timeout_seconds":0}`, `{"state":"on","timeout_seconds":61}`} {
		if w := post(h, "/relays/7/set", body); w.Code != http.StatusBadRequest {
			t.Errorf("pump-on %s: status %d, want 400", body, w.Code)
		}
	}
	if w := post(h, "/relays/7/set", `{"state":"on","timeout_seconds":5}`); w.Code != http.StatusOK {
		t.Errorf("bounded pump-on: status %d body %s", w.Code, w.Body.String())
	}
	if w := post(h, "/relays/7/set", `{"state":"off"}`); w.Code != http.StatusOK {
		t.Errorf("pump-off: status %d", w.Code)
	}
}

// TestWateringChannelsRefusedDuringCycle (audit 2.4, 2.8): valves and pump
// cannot be commanded on, and the bus cannot be scanned, while a cycle runs;
// lights/fans and any "off" still work.
func TestWateringChannelsRefusedDuringCycle(t *testing.T) {
	s, h := newGuardServer(t)
	if _, err := s.Irrigation.Enqueue(irrigation.Request{ZoneKey: "zone_1", DurationSeconds: 60, TriggerType: "manual_web"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	waitFlooding(t, s.Irrigation)

	if w := post(h, "/relays/2/set", `{"state":"on","timeout_seconds":5}`); w.Code != http.StatusConflict {
		t.Errorf("valve-on during cycle: status %d, want 409", w.Code)
	}
	if w := post(h, "/relays/7/set", `{"state":"on","timeout_seconds":5}`); w.Code != http.StatusConflict {
		t.Errorf("pump-on during cycle: status %d, want 409", w.Code)
	}
	if w := post(h, "/diagnostics/modbus/scan", ``); w.Code != http.StatusConflict {
		t.Errorf("modbus scan during cycle: status %d, want 409", w.Code)
	}
	if w := post(h, "/relays/4/set", `{"state":"on"}`); w.Code != http.StatusOK {
		t.Errorf("fans-on during cycle: status %d body %s", w.Code, w.Body.String())
	}
	if w := post(h, "/relays/8/set", `{"state":"on"}`); w.Code != http.StatusOK {
		t.Errorf("lights-on during cycle: status %d", w.Code)
	}
	// Off is always allowed — even on the pump mid-cycle.
	if w := post(h, "/relays/7/set", `{"state":"off"}`); w.Code != http.StatusOK {
		t.Errorf("pump-off during cycle: status %d", w.Code)
	}
}
