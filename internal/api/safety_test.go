package api

import (
	"net/http"
	"testing"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/safety"
)

func TestEmergencyStopAndReset(t *testing.T) {
	f := newFullServer(t)
	// Lights on first, so the stop has something to switch off.
	if w := f.call("POST", "/lighting/on", rack, "", ""); w.Code != http.StatusOK {
		t.Fatalf("lights on: %d", w.Code)
	}

	// An unknown actor is recorded as "api"; the stop still happens.
	w := f.call("POST", "/safety/emergency-stop", rack, "", `{"actor":"intruder","reason":"water on the floor"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("e-stop: %d %s", w.Code, w.Body.String())
	}
	var st safety.Status
	decode(t, w, &st)
	if !st.EmergencyStop.Active || st.EmergencyStop.Actor != "api" || st.EmergencyStop.Reason != "water on the floor" {
		t.Fatalf("e-stop status: %+v", st.EmergencyStop)
	}
	if ev := f.eventsOfType(t, "emergency_stop"); len(ev) != 1 || actorOf(ev[0]) != "api" {
		t.Fatalf("emergency_stop event: %+v", ev)
	}
	for _, ch := range devices.SafeOffChannels() {
		if f.relayState(t, ch) != relay.Off {
			t.Fatalf("relay %d still on after e-stop", ch)
		}
	}
	decode(t, f.call("GET", "/safety/status", visitor, "", ""), &st)
	if !st.EmergencyStop.Active {
		t.Fatal("GET /safety/status does not show the stop")
	}

	w = f.call("POST", "/safety/reset", rack, "", `{"actor":"manual_touch"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	decode(t, w, &st)
	if st.EmergencyStop.Active {
		t.Fatalf("still stopped after reset: %+v", st.EmergencyStop)
	}
	if ev := f.eventsOfType(t, "emergency_stop_reset"); len(ev) != 1 || actorOf(ev[0]) != "manual_touch" {
		t.Fatalf("reset event should carry the known actor: %+v", ev)
	}
	// Nothing latched: a second reset is a conflict, not a silent success.
	if w := f.call("POST", "/safety/reset", rack, "", ""); w.Code != http.StatusConflict {
		t.Fatalf("reset with nothing latched: want 409, got %d", w.Code)
	}

	// A bare curl (no body) stops the rack and is recorded as "api".
	w = f.call("POST", "/safety/emergency-stop", rack, "", "")
	decode(t, w, &st)
	if w.Code != http.StatusOK || !st.EmergencyStop.Active || st.EmergencyStop.Actor != "api" || st.EmergencyStop.Reason != "emergency stop" {
		t.Fatalf("bare e-stop: %d %+v", w.Code, st.EmergencyStop)
	}
	// So does a malformed body.
	if w := f.call("POST", "/safety/emergency-stop", rack, "", `{"reason":`); w.Code != http.StatusOK {
		t.Fatalf("e-stop with a broken body: want 200, got %d", w.Code)
	}
}

func TestEmergencyStopRoles(t *testing.T) {
	f := newFullServer(t)
	f.signIn(t, "steward-test", auth.RoleAdmin)
	viewer := f.signIn(t, "viewer-test", auth.RoleViewer)
	grower := f.signIn(t, "grower-test", auth.RoleOperator)
	if w := f.call("POST", "/safety/emergency-stop", visitor, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor: want 401, got %d", w.Code)
	}
	if w := f.call("POST", "/safety/emergency-stop", visitor, viewer, ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer: want 403, got %d", w.Code)
	}
	if w := f.call("POST", "/safety/emergency-stop", visitor, grower, ""); w.Code != http.StatusOK {
		t.Fatalf("grower: want 200, got %d", w.Code)
	}
	if w := f.call("POST", "/safety/reset", visitor, grower, ""); w.Code != http.StatusOK {
		t.Fatalf("grower reset: want 200, got %d", w.Code)
	}
	// Clearing a single lockout stays with the Steward.
	if w := f.call("POST", "/safety/lockouts/pump_no_flow/clear", visitor, grower, ""); w.Code != http.StatusForbidden {
		t.Fatalf("grower lockout clear: want 403, got %d", w.Code)
	}
}

func TestClearLockout(t *testing.T) {
	f := newFullServer(t)
	f.safety.ReportPumpNoFlow("level never moved")

	var list struct{ Lockouts []safety.Lockout }
	decode(t, f.call("GET", "/safety/lockouts", visitor, "", ""), &list)
	found := false
	for _, lo := range list.Lockouts {
		if lo.Key == safety.LockoutPumpNoFlow && !lo.Auto && lo.Reason == "level never moved" {
			found = true
		}
	}
	if !found {
		t.Fatalf("pump_no_flow lockout not listed: %+v", list.Lockouts)
	}

	w := f.call("POST", "/safety/lockouts/"+safety.LockoutPumpNoFlow+"/clear", rack, "", `{"actor":"not-a-screen"}`)
	var ok map[string]string
	decode(t, w, &ok)
	if w.Code != http.StatusOK || ok["status"] != "ok" {
		t.Fatalf("clear: %d %s", w.Code, w.Body.String())
	}
	if ev := f.eventsOfType(t, eventlog.EventSafetyLockoutClear); len(ev) != 1 || actorOf(ev[0]) != "api" {
		t.Fatalf("lockout clear event should be recorded as api: %+v", ev)
	}
	decode(t, f.call("GET", "/safety/lockouts", visitor, "", ""), &list)
	for _, lo := range list.Lockouts {
		if lo.Key == safety.LockoutPumpNoFlow {
			t.Fatal("lockout still listed after clear")
		}
	}
	if w := f.call("POST", "/safety/lockouts/"+safety.LockoutPumpNoFlow+"/clear", rack, "", ""); w.Code != http.StatusConflict {
		t.Fatalf("clearing a lockout that is not there: want 409, got %d", w.Code)
	}

	// Reset clears a latched lockout too, even with no e-stop.
	f.safety.ReportPumpNoFlow("again")
	if w := f.call("POST", "/safety/reset", rack, "", ""); w.Code != http.StatusOK {
		t.Fatalf("reset of a latched lockout: %d %s", w.Code, w.Body.String())
	}
}
