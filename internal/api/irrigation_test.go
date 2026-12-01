package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/storage"
)

// TestHandPurgeUsesZonePurgeSeconds (Austin, 2026-11-13): purge:true on the
// drain endpoint is a drain-only cycle for the zone's purge_seconds, tagged
// "purge"; a zone with purge off refuses it.
func TestHandPurgeUsesZonePurgeSeconds(t *testing.T) {
	s, h := newGuardServer(t)
	zone, err := s.Zones.GetByKey("zone_1")
	if err != nil || zone == nil {
		t.Fatalf("zone_1: %v", err)
	}
	var zcfg irrigation.ZoneConfig
	json.Unmarshal([]byte(zone.ConfigJSON), &zcfg)
	zcfg.PurgeSeconds = 45
	cfg, _ := json.Marshal(zcfg)
	zone.ConfigJSON = string(cfg)
	if err := s.Zones.Update(*zone); err != nil {
		t.Fatalf("update zone: %v", err)
	}

	w := post(h, "/irrigation/zones/zone_1/drain", `{"actor":"manual_touch","purge":true}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("purge: status %d body %s", w.Code, w.Body.String())
	}
	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["duration_seconds"] != float64(45) || resp["purge"] != true {
		t.Errorf("purge response %v, want duration 45 and purge true", resp)
	}
	// A second request for the same shelf lands in conflict (already running or queued).
	if w := post(h, "/irrigation/zones/zone_1/drain", `{"actor":"manual_touch","purge":true}`); w.Code != http.StatusConflict {
		t.Errorf("duplicate purge: status %d, want 409", w.Code)
	}
	s.Irrigation.StopAll(context.Background(), "test")
	waitIdle(t, s.Irrigation)

	// Purge off for the zone → refused, nothing queued.
	zcfg.PurgeSeconds = 0
	cfg, _ = json.Marshal(zcfg)
	zone.ConfigJSON = string(cfg)
	if err := s.Zones.Update(*zone); err != nil {
		t.Fatalf("update zone: %v", err)
	}
	if w := post(h, "/irrigation/zones/zone_1/drain", `{"actor":"manual_touch","purge":true}`); w.Code != http.StatusConflict {
		t.Errorf("purge with purge off: status %d body %s, want 409", w.Code, w.Body.String())
	}
	if st := s.Irrigation.Status(); st.Active != nil || len(st.Queue) != 0 {
		t.Errorf("refused purge still reached the engine: %+v", st)
	}
}

// TestStopDequeuesWaitingShelf: a shelf queued behind another's cycle can be
// taken back out with the stop endpoint (touch-screen Cancel, 2026-11-13).
func TestStopDequeuesWaitingShelf(t *testing.T) {
	s, h := newGuardServer(t)
	if _, err := s.Irrigation.Enqueue(irrigation.Request{ZoneKey: "zone_1", DurationSeconds: 60, TriggerType: "manual_web"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	waitFlooding(t, s.Irrigation)
	if w := post(h, "/irrigation/zones/zone_2/drain", `{"actor":"manual_touch"}`); w.Code != http.StatusAccepted {
		t.Fatalf("queue drain: status %d body %s", w.Code, w.Body.String())
	}
	if st := s.Irrigation.Status(); len(st.Queue) != 1 || st.Queue[0].ZoneKey != "zone_2" {
		t.Fatalf("queue = %+v, want zone_2 waiting", st.Queue)
	}
	if w := post(h, "/irrigation/zones/zone_2/stop", `{"actor":"manual_touch"}`); w.Code != http.StatusOK {
		t.Fatalf("cancel queued: status %d body %s", w.Code, w.Body.String())
	}
	st := s.Irrigation.Status()
	if len(st.Queue) != 0 {
		t.Errorf("queue still holds %+v after cancel", st.Queue)
	}
	if st.Active == nil || st.Active.ZoneKey != "zone_1" {
		t.Errorf("cancelling the queued shelf disturbed the running one: %+v", st.Active)
	}
}

// TestWaterNowRunsTheShelfSoakTime: a hand watering with no duration runs the
// shelf's moisture-rule soak time (what Edit Shelf's "Soak" field writes and
// the confirm dialog quotes), not the zone default no screen edits.
func TestWaterNowRunsTheShelfSoakTime(t *testing.T) {
	s, h := newGuardServer(t)
	zone, err := s.Zones.GetByKey("zone_1")
	if err != nil || zone == nil {
		t.Fatalf("zone_1: %v", err)
	}
	if err := s.Moisture.Upsert(storage.MoistureRule{ZoneID: zone.ID, Enabled: true,
		SensorKey: "soil_zone_1_moisture", TriggerBelow: 20, RunDurationSeconds: 420,
		MinimumIntervalMinutes: 240, SensorOfflineBehavior: "lockout"}); err != nil {
		t.Fatalf("upsert rule: %v", err)
	}
	w := post(h, "/irrigation/zones/zone_1/run", `{"actor":"manual_web","reason":"water now"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("run: status %d body %s", w.Code, w.Body.String())
	}
	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["duration_seconds"] != float64(420) {
		t.Errorf("water now ran %v s, want the rule's 420", resp["duration_seconds"])
	}
	// The harness cleanup stops the engine. Waiting here for "idle" raced the
	// soak start: once water is flowing a stop drains the tray first, so on a
	// busy machine the wait timed out (seen 2026-11-17 at load 9.8).
}

// A zone whose stored config cannot be read is not overwritten by a PATCH
// rebuilt from zero values.
func TestPatchZoneRefusesUnreadableConfig(t *testing.T) {
	s, _ := newGuardServer(t)
	z, err := s.Zones.GetByKey("zone_1")
	if err != nil || z == nil {
		t.Fatalf("zone_1: %v", err)
	}
	z.ConfigJSON = `{"drain_seconds":`
	if err := s.Zones.Update(*z); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Patch("/irrigation/zones/{zone_key}", s.handlePatchZone)
	req := httptest.NewRequest(http.MethodPatch, "/irrigation/zones/zone_1", strings.NewReader(`{"drain_seconds":120}`))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500: %s", w.Code, w.Body)
	}
	after, _ := s.Zones.GetByKey("zone_1")
	if after.ConfigJSON != `{"drain_seconds":` {
		t.Fatalf("stored config was overwritten: %q", after.ConfigJSON)
	}
}

// Run refusals carry their own status: unknown zone 404, bad duration 400,
// already running 409.
func TestRunZoneRefusalStatus(t *testing.T) {
	s, h := newGuardServer(t)
	if w := post(h, "/irrigation/zones/zone_9/run", `{"actor":"manual_web","duration_seconds":30}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown zone: status %d, want 404", w.Code)
	}
	if w := post(h, "/irrigation/zones/zone_1/run", `{"actor":"manual_web","duration_seconds":999999}`); w.Code != http.StatusBadRequest {
		t.Errorf("over-long run: status %d, want 400", w.Code)
	}
	if w := post(h, "/irrigation/zones/zone_1/run", `{"actor":"manual_web","duration_seconds":30}`); w.Code != http.StatusAccepted {
		t.Fatalf("first run: status %d, want 202: %s", w.Code, w.Body)
	}
	waitFlooding(t, s.Irrigation)
	if w := post(h, "/irrigation/zones/zone_1/run", `{"actor":"manual_web","duration_seconds":30}`); w.Code != http.StatusConflict {
		t.Errorf("second run while flooding: status %d, want 409", w.Code)
	}
	if w := post(h, "/irrigation/zones/zone_9/stop", `{"actor":"manual_web"}`); w.Code != http.StatusNotFound {
		t.Errorf("stop on an idle zone: status %d, want 404", w.Code)
	}
}

// Run, drain and stop treat an empty body alike: no fields, defaults apply.
func TestZoneCommandsAcceptAnEmptyBody(t *testing.T) {
	s, h := newGuardServer(t)
	if w := post(h, "/irrigation/zones/zone_2/drain", ""); w.Code != http.StatusAccepted {
		t.Fatalf("bare drain: %d %s", w.Code, w.Body)
	}
	if w := post(h, "/irrigation/zones/zone_2/stop", ""); w.Code != http.StatusOK {
		t.Fatalf("bare stop: %d %s", w.Code, w.Body)
	}
	waitIdle(t, s.Irrigation)
	if w := post(h, "/irrigation/zones/zone_1/run", ""); w.Code != http.StatusAccepted {
		t.Fatalf("bare run: %d %s", w.Code, w.Body)
	}
	if w := post(h, "/irrigation/zones/zone_1/run", "{"); w.Code != http.StatusBadRequest {
		t.Fatalf("malformed run: want 400, got %d", w.Code)
	}
}
