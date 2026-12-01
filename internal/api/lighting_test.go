package api

import (
	"context"
	"net/http"
	"testing"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/lighting"
)

func (f *fullServer) relayState(t *testing.T, ch int) relay.State {
	t.Helper()
	st, err := f.relay.GetChannel(context.Background(), ch)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestLightingStatus(t *testing.T) {
	f := newFullServer(t)
	for path, want := range map[string]lighting.Rule{
		"/lighting/status": {OnTime: "06:00", OffTime: "19:30"},
		"/fans/status":     {OnTime: "13:30", OffTime: "15:00"},
	} {
		w := f.call("GET", path, visitor, "", "")
		var st lighting.StatusView
		decode(t, w, &st)
		if w.Code != http.StatusOK || st.RelayState != "off" || st.Override != nil || st.Schedule == nil ||
			st.Schedule.OnTime != want.OnTime || st.Schedule.OffTime != want.OffTime {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if st.State != "scheduled_on" && st.State != "off" {
			t.Fatalf("%s: with no override the state follows the schedule, got %q", path, st.State)
		}
	}
}

// Lights and fans share scheduledSet: on/off force the relay and record an
// override, auto hands back to the schedule, /override takes the mode from
// the body, and an unknown actor is recorded as "api".
func TestScheduledSetModes(t *testing.T) {
	for _, c := range []struct {
		svc string
		ch  int
	}{{"lighting", devices.LightsChannel}, {"fans", devices.FansChannel}} {
		t.Run(c.svc, func(t *testing.T) {
			f := newFullServer(t)
			set := func(mode, body string) lighting.StatusView {
				t.Helper()
				w := f.call("POST", "/"+c.svc+"/"+mode, rack, "", body)
				if w.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", mode, w.Code, w.Body.String())
				}
				var st lighting.StatusView
				decode(t, w, &st)
				return st
			}

			st := set("on", `{"actor":"manual_touch"}`)
			if st.State != "manual_on" || st.RelayState != "on" || st.Override == nil || st.Override.Actor != "manual_touch" ||
				st.Override.Until != nil || f.relayState(t, c.ch) != relay.On {
				t.Fatalf("on: %+v", st)
			}
			st = set("off", `{"actor":"someone else"}`)
			if st.State != "manual_off" || st.RelayState != "off" || st.Override.Actor != "api" || f.relayState(t, c.ch) != relay.Off {
				t.Fatalf("off with an unknown actor: %+v", st)
			}
			// A bare POST (no body) still works.
			if st = set("on", ""); st.State != "manual_on" || st.Override.Actor != "api" {
				t.Fatalf("bare on: %+v", st)
			}
			st = set("override", `{"mode":"off","expires_minutes":30,"actor":"manual_web"}`)
			if st.State != "manual_off" || st.Override.Until == nil || st.Override.Actor != "manual_web" ||
				f.relayState(t, c.ch) != relay.Off {
				t.Fatalf("override off for 30 min: %+v", st)
			}
			st = set("auto", "")
			if st.Override != nil || st.State == "manual_on" || st.State == "manual_off" {
				t.Fatalf("auto must clear the override: %+v", st)
			}
			if n := len(f.eventsOfType(t, c.svc+"_override_cleared")); n != 1 {
				t.Fatalf("want one %s_override_cleared event, got %d", c.svc, n)
			}

			for _, body := range []string{`{"mode":"dim"}`, `{}`, ""} {
				if w := f.call("POST", "/"+c.svc+"/override", rack, "", body); w.Code != http.StatusBadRequest {
					t.Errorf("override %q: want 400, got %d", body, w.Code)
				}
			}

			// The mode is accepted but the relay cannot follow during an
			// e-stop: 409, so the screen shows why.
			f.safety.EmergencyStop(context.Background(), "api", "test")
			if w := f.call("POST", "/"+c.svc+"/on", rack, "", ""); w.Code != http.StatusConflict {
				t.Fatalf("on during e-stop: want 409, got %d %s", w.Code, w.Body.String())
			}
			if f.relayState(t, c.ch) != relay.Off {
				t.Fatal("relay switched on during an e-stop")
			}
		})
	}
}

func TestScheduledSetRoles(t *testing.T) {
	f := newFullServer(t)
	f.signIn(t, "steward-test", auth.RoleAdmin)
	viewer := f.signIn(t, "viewer-test", auth.RoleViewer)
	grower := f.signIn(t, "grower-test", auth.RoleOperator)
	if w := f.call("POST", "/lighting/on", visitor, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor: want 401, got %d", w.Code)
	}
	if w := f.call("POST", "/fans/auto", visitor, viewer, ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer: want 403, got %d", w.Code)
	}
	if w := f.call("POST", "/fans/on", visitor, grower, ""); w.Code != http.StatusOK {
		t.Fatalf("grower: want 200, got %d %s", w.Code, w.Body.String())
	}
	// The override records the screen ("actor" field), not the person.
	if ev := f.eventsOfType(t, "fans_override"); len(ev) != 1 || actorOf(ev[0]) != "api" {
		t.Fatalf("fans_override event: %+v", ev)
	}
}

func TestLightingScheduleGetPut(t *testing.T) {
	f := newFullServer(t)
	var sch lighting.Schedule
	w := f.call("GET", "/lighting/schedule", visitor, "", "")
	decode(t, w, &sch)
	if w.Code != http.StatusOK || !sch.Enabled || sch.Timezone != "America/Chicago" || sch.OnTime != "06:00" || sch.OffTime != "19:30" {
		t.Fatalf("default lighting schedule: %d %s", w.Code, w.Body.String())
	}

	put := `{"enabled":true,"timezone":"UTC","on_time":"07:00","off_time":"21:00","days":["mon","tue"]}`
	w = f.call("PUT", "/lighting/schedule", rack, "", put)
	decode(t, w, &sch)
	if w.Code != http.StatusOK || sch.OnTime != "07:00" || sch.Timezone != "UTC" || len(sch.Days) != 2 {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	decode(t, f.call("GET", "/lighting/schedule", visitor, "", ""), &sch)
	if sch.OnTime != "07:00" || sch.OffTime != "21:00" || sch.Timezone != "UTC" {
		t.Fatalf("GET after PUT: %+v", sch)
	}
	// The fan schedule is its own row.
	decode(t, f.call("GET", "/fans/schedule", visitor, "", ""), &sch)
	if sch.OnTime != "13:30" {
		t.Fatalf("fan schedule moved with the lights: %+v", sch)
	}
	if w := f.call("PUT", "/fans/schedule", rack, "", `{"enabled":false,"timezone":"UTC","on_time":"10:00","off_time":"11:00"}`); w.Code != http.StatusOK {
		t.Fatalf("put fans: %d %s", w.Code, w.Body.String())
	}
	if st := f.fans.Status(context.Background()); st.State != "disabled" {
		t.Fatalf("a disabled fan schedule should read disabled, got %q", st.State)
	}

	for name, body := range map[string]string{
		"bad JSON":     `{"on_time":`,
		"bad on time":  `{"timezone":"UTC","on_time":"7am","off_time":"21:00"}`,
		"bad timezone": `{"timezone":"Mars/Olympus","on_time":"07:00","off_time":"21:00"}`,
		"bad day":      `{"timezone":"UTC","on_time":"07:00","off_time":"21:00","days":["funday"]}`,
	} {
		if w := f.call("PUT", "/lighting/schedule", rack, "", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d", name, w.Code)
		}
	}
	if w := f.call("PUT", "/lighting/schedule", visitor, "", put); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor put: want 401, got %d", w.Code)
	}

	if err := f.schedules.Delete("lighting"); err != nil {
		t.Fatal(err)
	}
	if w := f.call("GET", "/lighting/schedule", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("missing schedule: want 404, got %d", w.Code)
	}
}

func TestListSpecies(t *testing.T) {
	f := newFullServer(t)
	var out struct{ Species []map[string]any }
	w := f.call("GET", "/species", visitor, "", "")
	decode(t, w, &out)
	if w.Code != http.StatusOK || len(out.Species) == 0 {
		t.Fatalf("species catalog: %d %s", w.Code, w.Body.String())
	}
}
