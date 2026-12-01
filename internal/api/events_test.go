package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/storage"
)

func listEvents(t *testing.T, f *fullServer, query, from, token string) []storage.Event {
	t.Helper()
	w := f.call("GET", "/events"+query, from, token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /events%s: %d %s", query, w.Code, w.Body.String())
	}
	var out struct{ Events []storage.Event }
	decode(t, w, &out)
	return out.Events
}

func actorOf(e storage.Event) string {
	if e.Actor == nil {
		return ""
	}
	return *e.Actor
}

func TestListEventsFilters(t *testing.T) {
	f := newFullServer(t)
	f.eventLog.Warn("test_warning", "first warning", "system", nil)
	f.eventLog.Warn("test_warning", "second warning", "system", nil)
	f.eventLog.Error("test_error", "an error", "system", map[string]any{"k": "v"})

	if evs := listEvents(t, f, "?type=test_warning", visitor, ""); len(evs) != 2 ||
		evs[0].EventType != "test_warning" || evs[1].EventType != "test_warning" {
		t.Fatalf("type filter: %+v", evs)
	}
	evs := listEvents(t, f, "?level=error", visitor, "")
	if len(evs) == 0 {
		t.Fatal("level filter found nothing")
	}
	for _, e := range evs {
		if e.Level != "error" {
			t.Fatalf("level=error returned a %s event: %+v", e.Level, e)
		}
	}
	if evs := listEvents(t, f, "?type=test_warning&limit=1", visitor, ""); len(evs) != 1 {
		t.Fatalf("limit=1 returned %d events", len(evs))
	}
	// A limit that is not a number falls back to the default.
	if evs := listEvents(t, f, "?type=test_warning&limit=lots", visitor, ""); len(evs) != 2 {
		t.Fatalf("bad limit: %d events", len(evs))
	}
	future := url.QueryEscape(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	if evs := listEvents(t, f, "?type=test_warning&from="+future, visitor, ""); len(evs) != 0 {
		t.Fatalf("from in the future returned %d events", len(evs))
	}
	past := url.QueryEscape(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	if evs := listEvents(t, f, "?type=test_warning&to="+past, visitor, ""); len(evs) != 0 {
		t.Fatalf("to in the past returned %d events", len(evs))
	}
	if evs := listEvents(t, f, "?type=nothing_like_this", visitor, ""); evs == nil || len(evs) != 0 {
		t.Fatalf("no match must be an empty list, not null: %+v", evs)
	}
	for _, q := range []string{"?from=yesterday", "?to=2026-13-01"} {
		w := f.call("GET", "/events"+q, visitor, "", "")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "RFC3339") {
			t.Errorf("%s: want 400 naming RFC3339, got %d %s", q, w.Code, w.Body.String())
		}
	}
}

// Visitors read the event feed, but it never names an operator: account
// events are rewritten and any actor that is an account name reads
// "operator". Signed-in callers see the record as it was written.
func TestListEventsRedactsNamesForVisitors(t *testing.T) {
	f := newFullServer(t)
	const steward, grower = "steward-test", "grower-test"
	stewardToken := f.signIn(t, steward, auth.RoleAdmin) // logs auth_setup_complete, user_created, user_signed_in
	f.signIn(t, grower, auth.RoleOperator)
	// An admin change made through the API is logged under the signed-in name.
	if w := f.call("POST", "/schedules", visitor, stewardToken, morningSoak); w.Code != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", w.Code, w.Body.String())
	}
	f.eventLog.Warn("vision_alert", "M-07 lost 3 plants", "camera", map[string]any{"batch": "M-07"})

	anon := listEvents(t, f, "", visitor, "")
	if len(anon) == 0 {
		t.Fatal("no events")
	}
	for _, e := range anon {
		a := actorOf(e)
		if a == steward || a == grower || strings.Contains(e.Message, steward) || strings.Contains(e.Message, grower) {
			t.Errorf("visitor feed names an operator: %+v", e)
		}
		if e.EventType == "user_signed_in" && (e.Message != "an operator signed in" || a != "operator" || e.DetailsJSON != nil) {
			t.Errorf("sign-in not anonymised: %+v", e)
		}
		if e.EventType == "user_created" && (e.Message != "an operator account was created" || a != "operator") {
			t.Errorf("account creation not anonymised: %+v", e)
		}
		if e.EventType == "schedule_updated" && (a != "operator" || e.Message != "schedule morning saved") {
			t.Errorf("admin change should keep its message and hide the name: %+v", e)
		}
		if e.EventType == "vision_alert" && (a != "camera" || e.DetailsJSON != nil ||
			!strings.Contains(e.Message, "sign in")) {
			t.Errorf("camera alert: the finding is for signed-in people, the camera actor stays: %+v", e)
		}
		if e.EventType == "startup_safe_state" && a != "startup" {
			t.Errorf("non-person actor rewritten: %+v", e)
		}
	}

	// The rack console and a signed-in operator see names. The visitor
	// address with a session cookie is a signed-in caller too.
	for _, who := range []struct{ from, token string }{{rack, ""}, {visitor, stewardToken}} {
		seen := map[string]string{}
		for _, e := range listEvents(t, f, "", who.from, who.token) {
			seen[e.EventType+"/"+actorOf(e)] = e.Message
		}
		if _, ok := seen["user_signed_in/"+steward]; !ok {
			t.Errorf("%s: sign-in should name %s: %v", who.from, steward, seen)
		}
		if _, ok := seen["schedule_updated/"+steward]; !ok {
			t.Errorf("%s: schedule change should name %s: %v", who.from, steward, seen)
		}
		if msg := seen["vision_alert"+"/camera"]; msg != "M-07 lost 3 plants" {
			t.Errorf("%s: camera alert should be shown in full, got %q", who.from, msg)
		}
	}

	// A proxied request from the box itself is a visitor, not the rack.
	req := httptestRequest("GET", "/api/v1/events?type=user_signed_in", rack)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	w := serve(f.h, req)
	if strings.Contains(w.Body.String(), steward) {
		t.Fatalf("proxied loopback request saw a name: %s", w.Body.String())
	}
}

func TestListRelayActions(t *testing.T) {
	f := newFullServer(t)
	// The manager forced the safe channels off at startup.
	w := f.call("GET", "/relay-actions?limit=2", visitor, "", "")
	var out struct {
		RelayActions []storage.RelayAction `json:"relay_actions"`
	}
	decode(t, w, &out)
	if w.Code != http.StatusOK || len(out.RelayActions) != 2 {
		t.Fatalf("relay actions: %d %s", w.Code, w.Body.String())
	}
	if w := f.call("GET", "/relay-actions?from=nope", visitor, "", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("bad from: want 400, got %d", w.Code)
	}
}
