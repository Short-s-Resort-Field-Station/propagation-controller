package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"propagation-controller/internal/storage"
)

// Moisture control for a zone: unset until a Steward saves a rule, then the
// saved rule (with its defaults filled in) comes back on GET.
func TestMoistureControlGetPut(t *testing.T) {
	f := newFullServer(t)

	w := f.call("GET", "/irrigation/zones/zone_1/moisture-control", visitor, "", "")
	var unset map[string]any
	decode(t, w, &unset)
	if w.Code != http.StatusOK || unset["configured"] != false || unset["zone_key"] != "zone_1" {
		t.Fatalf("unset rule: %d %s", w.Code, w.Body.String())
	}
	if w := f.call("GET", "/irrigation/zones/zone_9/moisture-control", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown zone GET: want 404, got %d", w.Code)
	}

	good := `{"enabled":true,"sensor_key":"soil_zone_1_moisture","trigger_below":30,"recovered_above":45,
		"run_duration_seconds":600,"minimum_interval_minutes":120,"max_cycles_per_day":4}`
	// Changing automation is a Steward's job: a visitor is turned away
	// before the handler runs.
	if w := f.call("PUT", "/irrigation/zones/zone_1/moisture-control", visitor, "", good); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor PUT: want 401, got %d", w.Code)
	}
	w = f.call("PUT", "/irrigation/zones/zone_1/moisture-control", rack, "", good)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", w.Code, w.Body.String())
	}
	var saved storage.MoistureRule
	decode(t, w, &saved)
	if saved.ZoneKey != "zone_1" || !saved.Enabled || saved.TriggerBelow != 30 || saved.RecoveredAbove == nil ||
		*saved.RecoveredAbove != 45 || saved.RunDurationSeconds != 600 || saved.SensorOfflineBehavior != "lockout" {
		t.Fatalf("saved rule wrong (offline behaviour should default to lockout): %+v", saved)
	}
	var got storage.MoistureRule
	decode(t, f.call("GET", "/irrigation/zones/zone_1/moisture-control", visitor, "", ""), &got)
	if got.ID != saved.ID || got.TriggerBelow != 30 || got.MaxCyclesPerDay == nil || *got.MaxCyclesPerDay != 4 {
		t.Fatalf("GET after PUT: %+v", got)
	}
	if ev := f.eventsOfType(t, "moisture_control_updated"); len(ev) != 1 || ev[0].Actor == nil || *ev[0].Actor != "Rack Console" {
		t.Fatalf("want one moisture_control_updated event by the rack console, got %+v", ev)
	}

	if w := f.call("PUT", "/irrigation/zones/zone_9/moisture-control", rack, "", good); w.Code != http.StatusNotFound {
		t.Fatalf("unknown zone PUT: want 404, got %d", w.Code)
	}
	for name, body := range map[string]string{
		"bad JSON":             `{"enabled":`,
		"no sensor":            `{"trigger_below":30,"run_duration_seconds":60}`,
		"trigger at 0":         `{"sensor_key":"s","trigger_below":0,"run_duration_seconds":60}`,
		"trigger at 100":       `{"sensor_key":"s","trigger_below":100,"run_duration_seconds":60}`,
		"recovered below":      `{"sensor_key":"s","trigger_below":30,"recovered_above":30,"run_duration_seconds":60}`,
		"no run time":          `{"sensor_key":"s","trigger_below":30,"run_duration_seconds":0}`,
		"run past max flood":   `{"sensor_key":"s","trigger_below":30,"run_duration_seconds":1801}`,
		"negative interval":    `{"sensor_key":"s","trigger_below":30,"run_duration_seconds":60,"minimum_interval_minutes":-1}`,
		"zero cycles a day":    `{"sensor_key":"s","trigger_below":30,"run_duration_seconds":60,"max_cycles_per_day":0}`,
		"bad offline behavior": `{"sensor_key":"s","trigger_below":30,"run_duration_seconds":60,"sensor_offline_behavior":"panic"}`,
	} {
		if w := f.call("PUT", "/irrigation/zones/zone_1/moisture-control", rack, "", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
	}
	// A refused PUT leaves the saved rule alone.
	decode(t, f.call("GET", "/irrigation/zones/zone_1/moisture-control", visitor, "", ""), &got)
	if got.TriggerBelow != 30 || got.RunDurationSeconds != 600 {
		t.Fatalf("a refused PUT changed the rule: %+v", got)
	}
}

const morningSoak = `{"schedule_key":"morning","type":"irrigation","enabled":true,
	"rule":{"zone_key":"zone_2","start_time":"07:30","duration_seconds":900,"days":["mon","thu"]}}`

func TestIrrigationScheduleCRUD(t *testing.T) {
	f := newFullServer(t)

	// The list is irrigation-only: the seeded lighting and fan rows stay out.
	var list struct{ Schedules []storage.ScheduleRow }
	w := f.call("GET", "/schedules", visitor, "", "")
	decode(t, w, &list)
	if w.Code != http.StatusOK || list.Schedules == nil || len(list.Schedules) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}

	w = f.call("POST", "/schedules", rack, "", morningSoak)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var row storage.ScheduleRow
	decode(t, w, &row)
	if row.ID == 0 || row.ScheduleKey != "morning" || row.Name != "morning" || row.Type != "irrigation" ||
		!row.Enabled || row.Timezone != "America/Chicago" || row.MissedRunPolicy != "skip" {
		t.Fatalf("created row (name and timezone default): %+v", row)
	}
	var rule struct {
		ZoneKey         string   `json:"zone_key"`
		DurationSeconds int      `json:"duration_seconds"`
		Days            []string `json:"days"`
	}
	if err := json.Unmarshal([]byte(row.RuleJSON), &rule); err != nil || rule.ZoneKey != "zone_2" ||
		rule.DurationSeconds != 900 || len(rule.Days) != 2 {
		t.Fatalf("rule_json %q: %v", row.RuleJSON, err)
	}
	if w := f.call("POST", "/schedules", rack, "", morningSoak); w.Code != http.StatusConflict {
		t.Fatalf("second create of the same key: want 409, got %d", w.Code)
	}

	decode(t, f.call("GET", "/schedules", visitor, "", ""), &list)
	if len(list.Schedules) != 1 || list.Schedules[0].ScheduleKey != "morning" {
		t.Fatalf("list after create: %+v", list.Schedules)
	}
	if w := f.call("GET", "/schedules/morning", visitor, "", ""); w.Code != http.StatusOK {
		t.Fatalf("get: %d", w.Code)
	}
	if w := f.call("GET", "/schedules/nope", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get unknown: want 404, got %d", w.Code)
	}

	// PUT takes the key from the path, not the body.
	put := `{"schedule_key":"ignored","name":"Morning soak","type":"irrigation","enabled":false,"timezone":"UTC",
		"rule":{"zone_key":"zone_2","start_time":"08:00","duration_seconds":600}}`
	w = f.call("PUT", "/schedules/morning", rack, "", put)
	if w.Code != http.StatusOK {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	decode(t, w, &row)
	if row.ScheduleKey != "morning" || row.Name != "Morning soak" || row.Enabled || row.Timezone != "UTC" {
		t.Fatalf("put result: %+v", row)
	}
	if got, _ := f.schedules.GetByKey("ignored"); got != nil {
		t.Fatal("PUT created a row under the body's key")
	}

	w = f.call("DELETE", "/schedules/morning", rack, "", "")
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("delete: want 204 with no body, got %d %q", w.Code, w.Body.String())
	}
	if w := f.call("GET", "/schedules/morning", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get after delete: want 404, got %d", w.Code)
	}
	if n := len(f.eventsOfType(t, "schedule_deleted")); n != 1 {
		t.Fatalf("want one schedule_deleted event, got %d", n)
	}

	// Visitors read; they do not write.
	if w := f.call("POST", "/schedules", visitor, "", morningSoak); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor create: want 401, got %d", w.Code)
	}
	if w := f.call("DELETE", "/schedules/morning", visitor, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor delete: want 401, got %d", w.Code)
	}
}

func TestIrrigationScheduleRefusals(t *testing.T) {
	f := newFullServer(t)
	soak := func(key, typ, zone, start string, secs int) string {
		b, _ := json.Marshal(map[string]any{"schedule_key": key, "type": typ,
			"rule": map[string]any{"zone_key": zone, "start_time": start, "duration_seconds": secs}})
		return string(b)
	}
	for name, body := range map[string]string{
		// The seeded zones flood for at most 1800 s.
		"longer than max flood": soak("long", "irrigation", "zone_1", "07:00", 1801),
		"no key":                soak("", "irrigation", "zone_1", "07:00", 60),
		"lighting type":         soak("x", "lighting", "zone_1", "07:00", 60),
		"unknown zone":          soak("x", "irrigation", "zone_9", "07:00", 60),
		"bad start":             soak("x", "irrigation", "zone_1", "25:00", 60),
		"no duration":           soak("x", "irrigation", "zone_1", "07:00", 0),
		"bad day":               `{"schedule_key":"x","type":"irrigation","rule":{"zone_key":"zone_1","start_time":"07:00","duration_seconds":60,"days":["someday"]}}`,
		"bad JSON":              `{"schedule_key":`,
	} {
		w := f.call("POST", "/schedules", rack, "", body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
		if name == "longer than max flood" && !strings.Contains(w.Body.String(), "max flood") {
			t.Errorf("max flood refusal should say why: %s", w.Body.String())
		}
	}
	// Exactly the max flood is allowed.
	if w := f.call("POST", "/schedules", rack, "", soak("edge", "irrigation", "zone_1", "07:00", 1800)); w.Code != http.StatusCreated {
		t.Fatalf("duration at the max flood: want 201, got %d %s", w.Code, w.Body.String())
	}
	if w := f.call("PUT", "/schedules/edge", rack, "", soak("edge", "irrigation", "zone_1", "07:00", 1801)); w.Code != http.StatusBadRequest {
		t.Fatalf("PUT past max flood: want 400, got %d", w.Code)
	}

	// The lighting schedule cannot be deleted through this route.
	w := f.call("DELETE", "/schedules/lighting", rack, "", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("delete lighting: want 400, got %d", w.Code)
	}
	if row, _ := f.schedules.GetByKey("lighting"); row == nil {
		t.Fatal("the lighting schedule was deleted")
	}
}

// The /schedules routes manage irrigation schedules only: the lights' and
// fans' rows cannot be overwritten or deleted through them.
func TestSchedulesRoutesLeaveLightsAndFansAlone(t *testing.T) {
	f := newFullServer(t)
	body := `{"schedule_key":"fans","type":"irrigation","rule":{"zone_key":"zone_1","start_time":"07:00","duration_seconds":60}}`
	for _, key := range []string{"lighting", "fans"} {
		before, _ := f.schedules.GetByKey(key)
		if before == nil {
			t.Fatalf("%s schedule not seeded", key)
		}
		if w := f.call("PUT", "/schedules/"+key, rack, "", body); w.Code != http.StatusBadRequest {
			t.Errorf("PUT /schedules/%s: want 400, got %d", key, w.Code)
		}
		if w := f.call("DELETE", "/schedules/"+key, rack, "", ""); w.Code != http.StatusBadRequest {
			t.Errorf("DELETE /schedules/%s: want 400, got %d", key, w.Code)
		}
		after, _ := f.schedules.GetByKey(key)
		if after == nil || after.Type != before.Type || after.RuleJSON != before.RuleJSON {
			t.Errorf("%s schedule changed: %+v -> %+v", key, before, after)
		}
	}
	if w := f.call("DELETE", "/schedules/no-such", rack, "", ""); w.Code != http.StatusNotFound {
		t.Errorf("DELETE unknown schedule: want 404, got %d", w.Code)
	}
}
