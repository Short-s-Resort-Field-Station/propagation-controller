package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/storage"
)

const (
	lanAddr  = "192.168.1.50:5000" // a phone on the LAN: anonymous unless signed in
	rackAddr = "127.0.0.1:5000"    // the kiosk: the implicit "Rack Console"
)

// quickZone makes zone_1's cycles short: no drain-back wait and no purge,
// so a one-second run finishes inside the test.
func quickZone(t *testing.T, f *fullServer) {
	t.Helper()
	zones := storage.NewZoneRepo(f.db)
	zone, err := zones.GetByKey("zone_1")
	if err != nil || zone == nil {
		t.Fatalf("zone_1: %v", err)
	}
	if err := irrigation.SetConfig(zone, irrigation.ZoneConfig{DefaultRunSeconds: 1}); err != nil {
		t.Fatal(err)
	}
	if err := zones.Update(*zone); err != nil {
		t.Fatal(err)
	}
}

func relayActions(t *testing.T, f *fullServer) []storage.RelayAction {
	t.Helper()
	actions, err := storage.NewRelayActionRepo(f.db).List(nil, nil, 500)
	if err != nil {
		t.Fatal(err)
	}
	return actions
}

// actionsSince are the relay actions logged after the first n (List is
// newest first).
func actionsSince(t *testing.T, f *fullServer, n int) []storage.RelayAction {
	t.Helper()
	all := relayActions(t, f)
	return all[:len(all)-n]
}

func latestCycle(t *testing.T, f *fullServer) storage.Cycle {
	t.Helper()
	cycles, err := storage.NewCycleRepo(f.db).List("", 1)
	if err != nil || len(cycles) != 1 {
		t.Fatalf("cycles: %v %+v", err, cycles)
	}
	return cycles[0]
}

func eventUser(t *testing.T, e storage.Event) string {
	t.Helper()
	if e.DetailsJSON == nil {
		return ""
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(*e.DetailsJSON), &d); err != nil {
		t.Fatalf("details %q: %v", *e.DetailsJSON, err)
	}
	u, _ := d[eventlog.DetailUser].(string)
	return u
}

func wantEventUser(t *testing.T, f *fullServer, typ, want string) {
	t.Helper()
	evs := f.eventsOfType(t, typ)
	if len(evs) == 0 {
		t.Fatalf("no %s event", typ)
	}
	if got := eventUser(t, evs[0]); got != want {
		t.Errorf("%s user = %q, want %q (details %v)", typ, got, want, deref(evs[0].DetailsJSON))
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func waitEngineIdle(t *testing.T, f *fullServer) { t.Helper(); waitIdle(t, f.engine) }

// A Grower runs a shelf from the dashboard: the cycle keeps manual_web as its
// trigger and records the Grower, and so does every relay the cycle moves
// (their actor stays "system", as before).
func TestDashboardRunRecordsPerson(t *testing.T) {
	f := newFullServer(t)
	f.startEngine(t)
	quickZone(t, f)
	f.signIn(t, "steward1", auth.RoleAdmin)
	grower := f.signIn(t, "grower1", auth.RoleOperator)
	before := len(relayActions(t, f))

	w := f.call(http.MethodPost, "/irrigation/zones/zone_1/run", lanAddr, grower, `{"actor":"manual_web","duration_seconds":1}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("run: %d %s", w.Code, w.Body.String())
	}
	waitEngineIdle(t, f)

	c := latestCycle(t, f)
	if c.TriggerType != "manual_web" || c.RequestedBy == nil || *c.RequestedBy != "grower1" {
		t.Fatalf("cycle trigger_type=%q requested_by=%v, want manual_web / grower1", c.TriggerType, deref(c.RequestedBy))
	}
	actions := actionsSince(t, f, before)
	if len(actions) < 4 { // valve on, pump on, pump off, valve off
		t.Fatalf("cycle moved %d relays, want at least 4: %+v", len(actions), actions)
	}
	for _, a := range actions {
		if a.RequestedBy == nil || *a.RequestedBy != "grower1" || a.Actor != "system" {
			t.Errorf("relay %d %s: actor=%q requested_by=%v, want system / grower1",
				a.RelayChannel, a.RequestedState, a.Actor, deref(a.RequestedBy))
		}
	}
	wantEventUser(t, f, eventlog.EventCycleStarted, "grower1")
	if evs := f.eventsOfType(t, eventlog.EventCycleStarted); *evs[0].Actor != "manual_web" {
		t.Errorf("cycle_started actor = %q, want the screen label manual_web", *evs[0].Actor)
	}

	// A drain is recorded the same way.
	w = f.call(http.MethodPost, "/irrigation/zones/zone_1/drain", lanAddr, grower, `{"actor":"manual_web","duration_seconds":1}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("drain: %d %s", w.Code, w.Body.String())
	}
	waitEngineIdle(t, f)
	if c := latestCycle(t, f); c.TriggerType != "manual_web" || c.RequestedBy == nil || *c.RequestedBy != "grower1" {
		t.Fatalf("drain cycle trigger_type=%q requested_by=%v", c.TriggerType, deref(c.RequestedBy))
	}
}

// The kiosk on the unit is the implicit user "Rack Console": every control
// command from it records that name next to its manual_touch label, and the
// events for those commands carry it as their user detail.
func TestRackConsoleRecordedAsPerson(t *testing.T) {
	f := newFullServer(t)
	const rc = "Rack Console"
	before := len(relayActions(t, f))

	if w := f.call(http.MethodPost, "/relays/4/set", rackAddr, "", `{"state":"on","actor":"manual_touch"}`); w.Code != http.StatusOK {
		t.Fatalf("relay set: %d %s", w.Code, w.Body.String())
	}
	if w := f.call(http.MethodPost, "/lighting/on", rackAddr, "", `{"actor":"manual_touch"}`); w.Code != http.StatusOK {
		t.Fatalf("lights on: %d %s", w.Code, w.Body.String())
	}
	if w := f.call(http.MethodPost, "/fans/auto", rackAddr, "", `{"actor":"manual_touch"}`); w.Code != http.StatusOK {
		t.Fatalf("fans auto: %d %s", w.Code, w.Body.String())
	}
	if w := f.call(http.MethodPost, "/safety/emergency-stop", rackAddr, "", `{"actor":"manual_touch"}`); w.Code != http.StatusOK {
		t.Fatalf("e-stop: %d %s", w.Code, w.Body.String())
	}
	if w := f.call(http.MethodPost, "/safety/reset", rackAddr, "", `{"actor":"manual_touch"}`); w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	if w := f.call(http.MethodPost, "/relays/all-off", rackAddr, "", `{"actor":"manual_touch"}`); w.Code != http.StatusOK {
		t.Fatalf("all-off: %d %s", w.Code, w.Body.String())
	}
	if w := f.call(http.MethodPost, "/system/shutdown", rackAddr, "", `{"actor":"manual_touch"}`); w.Code != http.StatusAccepted {
		t.Fatalf("shutdown: %d %s", w.Code, w.Body.String())
	}

	actions := actionsSince(t, f, before)
	if len(actions) == 0 {
		t.Fatal("no relay actions logged")
	}
	for _, a := range actions {
		if a.RequestedBy == nil || *a.RequestedBy != rc {
			t.Errorf("relay %d %s (actor %q): requested_by=%v, want %q",
				a.RelayChannel, a.RequestedState, a.Actor, deref(a.RequestedBy), rc)
		}
	}
	// The screen label is still each command's actor.
	labels := map[string]bool{}
	for _, a := range actions {
		labels[a.Actor] = true
	}
	for _, want := range []string{"manual_touch", "safety_supervisor"} {
		if !labels[want] {
			t.Errorf("no relay action with actor %q; got %v", want, labels)
		}
	}
	for _, typ := range []string{"lighting_override", "emergency_stop", "emergency_stop_reset", "relays_all_off", "system_shutdown_requested"} {
		wantEventUser(t, f, typ, rc)
		if evs := f.eventsOfType(t, typ); *evs[0].Actor != "manual_touch" {
			t.Errorf("%s actor = %q, want manual_touch", typ, *evs[0].Actor)
		}
	}
}

// Schedules and moisture rules ask on nobody's behalf: their cycles and the
// relays those move record no person.
func TestAutomaticRunsRecordNoPerson(t *testing.T) {
	f := newFullServer(t)
	f.startEngine(t)
	quickZone(t, f)
	for _, trigger := range []string{storage.TriggerSchedule, storage.TriggerMoisture} {
		before := len(relayActions(t, f))
		if _, err := f.engine.Enqueue(irrigation.Request{ZoneKey: "zone_1", DurationSeconds: 1, TriggerType: trigger, TriggerSource: trigger}); err != nil {
			t.Fatalf("%s enqueue: %v", trigger, err)
		}
		waitEngineIdle(t, f)
		if c := latestCycle(t, f); c.TriggerType != trigger || c.RequestedBy != nil {
			t.Errorf("%s cycle: trigger_type=%q requested_by=%v, want NULL", trigger, c.TriggerType, deref(c.RequestedBy))
		}
		for _, a := range actionsSince(t, f, before) {
			if a.RequestedBy != nil {
				t.Errorf("%s relay %d: requested_by=%q, want NULL", trigger, a.RelayChannel, *a.RequestedBy)
			}
		}
		if u := eventUser(t, f.eventsOfType(t, eventlog.EventCycleStarted)[0]); u != "" {
			t.Errorf("%s cycle_started carries user %q", trigger, u)
		}
	}
}

// The public reads never name the person who asked; signed-in reads do.
func TestRequestedByOnlyForSignedIn(t *testing.T) {
	f := newFullServer(t)
	f.startEngine(t)
	quickZone(t, f)
	f.signIn(t, "steward1", auth.RoleAdmin)
	grower := f.signIn(t, "grower1", auth.RoleOperator)

	if w := f.call(http.MethodPost, "/irrigation/zones/zone_1/run", lanAddr, grower, `{"actor":"manual_web","duration_seconds":1}`); w.Code != http.StatusAccepted {
		t.Fatalf("run: %d %s", w.Code, w.Body.String())
	}
	waitEngineIdle(t, f)
	if w := f.call(http.MethodPost, "/relays/all-off", lanAddr, grower, `{"actor":"manual_web"}`); w.Code != http.StatusOK {
		t.Fatalf("all-off: %d %s", w.Code, w.Body.String())
	}
	cycleID := latestCycle(t, f).ID

	reads := []string{
		"/relay-actions",
		"/irrigation/cycles",
		fmt.Sprintf("/irrigation/cycles/%d", cycleID),
		"/irrigation/zones",
		"/irrigation/zones/zone_1",
		"/events?limit=500",
	}
	for _, path := range reads {
		anon := f.call(http.MethodGet, path, lanAddr, "", "")
		if anon.Code != http.StatusOK {
			t.Fatalf("anonymous GET %s: %d", path, anon.Code)
		}
		body := anon.Body.String()
		for _, leak := range []string{"grower1", "requested_by", `\"user\"`, `"user"`} {
			if strings.Contains(body, leak) {
				t.Errorf("anonymous GET %s contains %s:\n%s", path, leak, body)
			}
		}

		signed := f.call(http.MethodGet, path, lanAddr, grower, "")
		if signed.Code != http.StatusOK {
			t.Fatalf("signed-in GET %s: %d", path, signed.Code)
		}
		if !strings.Contains(signed.Body.String(), "grower1") {
			t.Errorf("signed-in GET %s does not name the person:\n%s", path, signed.Body.String())
		}
	}

	// JSON field names the dashboard reads.
	var cycles struct {
		Cycles []map[string]any `json:"cycles"`
	}
	decode(t, f.call(http.MethodGet, "/irrigation/cycles", lanAddr, grower, ""), &cycles)
	if cycles.Cycles[0]["requested_by"] != "grower1" || cycles.Cycles[0]["trigger_type"] != "manual_web" {
		t.Errorf("signed-in cycle = %v", cycles.Cycles[0])
	}
	var actions struct {
		Actions []map[string]any `json:"relay_actions"`
	}
	decode(t, f.call(http.MethodGet, "/relay-actions", lanAddr, grower, ""), &actions)
	if actions.Actions[0]["requested_by"] != "grower1" || actions.Actions[0]["actor"] != "manual_web" {
		t.Errorf("signed-in relay action = %v", actions.Actions[0])
	}
	var events struct {
		Events []storage.Event `json:"events"`
	}
	decode(t, f.call(http.MethodGet, "/events?type=relays_all_off", lanAddr, grower, ""), &events)
	if len(events.Events) != 1 || eventUser(t, events.Events[0]) != "grower1" {
		t.Errorf("signed-in relays_all_off event = %+v", events.Events)
	}
}

func TestPublicFeedDropsUserDetail(t *testing.T) {
	withUser := `{"reason":"leak","user":"grower1"}`
	only := `{"user":"grower1"}`
	none := `{"reason":"leak"}`
	evs := []storage.Event{
		{EventType: "emergency_stop", DetailsJSON: &withUser, Actor: strPtr("manual_web")},
		{EventType: "relays_all_off", DetailsJSON: &only, Actor: strPtr("manual_touch")},
		{EventType: "emergency_stop", DetailsJSON: &none, Actor: strPtr("manual_web")},
	}
	redactAccountEvents(evs)
	if got := deref(evs[0].DetailsJSON); got != `{"reason":"leak"}` {
		t.Errorf("details = %s, want the user dropped and the rest kept", got)
	}
	if evs[1].DetailsJSON != nil {
		t.Errorf("details with only a user = %s, want none", *evs[1].DetailsJSON)
	}
	if evs[2].DetailsJSON != &none {
		t.Error("details without a user must pass through untouched")
	}
	if *evs[0].Actor != "manual_web" {
		t.Errorf("screen label changed to %q", *evs[0].Actor)
	}

	live := eventlog.SystemEvent{EventType: "lights_override", Actor: "manual_web",
		Details: map[string]any{"expires_minutes": 0, eventlog.DetailUser: "grower1"}}
	out := redactSystemEvent(live).(eventlog.SystemEvent)
	if _, ok := out.Details[eventlog.DetailUser]; ok || out.Details["expires_minutes"] != 0 || out.Actor != "manual_web" {
		t.Errorf("stream payload = %+v", out)
	}
	if live.Details[eventlog.DetailUser] != "grower1" {
		t.Error("redaction must not edit the hub's shared details")
	}
}
