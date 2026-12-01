package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// The public page is read-only for anyone who is not signed in, and the
// reads in readGateFor are not part of it: a visitor gets 401 before any
// handler runs.
func TestGatedReadsNeedSignIn(t *testing.T) {
	h := newRouter(Deps{})
	for _, path := range []string{
		"/api/v1/users",
		"/api/v1/system/box", "/api/v1/export/batches.csv", "/api/v1/export/batch-log.csv",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "203.0.113.9:5000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("anonymous GET %s: want 401, got %d (%s)", path, w.Code, w.Body.String())
		}
	}
	if g, _ := readGateFor("/api/v1/users"); g.role != "admin" {
		t.Errorf("/users should need a Steward, got %q", g.role)
	}
}

// Loopback without forwarding headers is the rack console; the same loopback
// socket behind a proxy (cloudflared adds X-Forwarded-For / Cf-Connecting-Ip)
// is an anonymous visitor.
func TestResolveUserLoopbackOnlyWithoutProxyHeaders(t *testing.T) {
	s := &Server{}
	mk := func(remote string, hdr map[string]string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return r
	}
	if u := s.resolveUser(mk("127.0.0.1:51000", nil)); u == nil || !u.Implicit || u.Role != "admin" {
		t.Fatalf("bare loopback should be the implicit rack console, got %+v", u)
	}
	if u := s.resolveUser(mk("127.0.0.1:51000", map[string]string{"X-Forwarded-For": "203.0.113.9"})); u != nil {
		t.Fatalf("forwarded loopback must be anonymous, got %+v", u)
	}
	if u := s.resolveUser(mk("127.0.0.1:51000", map[string]string{"Cf-Connecting-Ip": "203.0.113.9"})); u != nil {
		t.Fatalf("cloudflare loopback must be anonymous, got %+v", u)
	}
	if u := s.resolveUser(mk("192.168.5.20:51000", nil)); u != nil {
		t.Fatalf("LAN caller must be anonymous, got %+v", u)
	}
}

// The public event feed never carries an operator's name.
func TestEventsAnonymisedForAnonymousCallers(t *testing.T) {
	steward := "austin-test"
	evs := []storage.Event{
		{EventType: "user_signed_in", Message: steward + " signed in", Actor: &steward},
		{EventType: "user_created", Message: "operator account created: " + steward + " (admin)", Actor: strPtr("system")},
		{EventType: "startup_complete", Message: "propagationd started", Actor: strPtr("system")},
	}
	redactAccountEvents(evs)
	for _, e := range evs[:2] {
		if strings.Contains(e.Message, steward) || (e.Actor != nil && *e.Actor == steward) {
			t.Fatalf("operator name leaked into public event: %+v", e)
		}
	}
	if evs[0].Message != "an operator signed in" || *evs[0].Actor != "operator" {
		t.Fatalf("sign-in not anonymised: %+v", evs[0])
	}
	if evs[2].Message != "propagationd started" || *evs[2].Actor != "system" {
		t.Fatalf("non-account event must pass through untouched: %+v", evs[2])
	}
	changed := []storage.Event{{EventType: "settings_updated", Message: "settings updated", Actor: &steward}}
	redactAccountEvents(changed)
	if *changed[0].Actor != "operator" || changed[0].Message != "settings updated" {
		t.Fatalf("admin change must keep its message and hide the name: %+v", changed[0])
	}
}

func strPtr(s string) *string { return &s }

func TestStreamPayloadAnonymised(t *testing.T) {
	in := eventlog.SystemEvent{EventType: "user_signed_in", Message: "austin-test signed in", Actor: "austin-test", Level: "info"}
	out := redactSystemEvent(in).(eventlog.SystemEvent)
	if out.Message != "an operator signed in" || out.Actor != "operator" || out.Level != "info" {
		t.Fatalf("stream payload not anonymised: %+v", out)
	}
	if in.Actor != "austin-test" {
		t.Fatal("redaction must not mutate the shared payload")
	}
	plain := eventlog.SystemEvent{EventType: "startup_complete", Message: "propagationd started", Actor: "system"}
	if got := redactSystemEvent(plain).(eventlog.SystemEvent); got.Message != "propagationd started" || got.Actor != "system" {
		t.Fatalf("non-account event altered: %+v", got)
	}
	// An admin change is logged under the user's name; the public stream
	// shows "operator" instead.
	change := eventlog.SystemEvent{EventType: "settings_updated", Message: "settings updated", Actor: "austin-test"}
	if got := redactSystemEvent(change).(eventlog.SystemEvent); got.Actor != "operator" || got.Message != "settings updated" {
		t.Fatalf("named actor on a settings change not anonymised: %+v", got)
	}
}

// TestSetupOnlyFromLoopback (audit 1.2): the LAN is an IoT subnet; only the
// unit itself may claim first-boot setup.
func TestSetupOnlyFromLoopback(t *testing.T) {
	cases := []struct {
		remote string
		xff    string
		want   bool
	}{
		{"127.0.0.1:5000", "", true},
		{"[::1]:5000", "", true},
		{"192.168.5.20:5000", "", false},
		{"10.0.0.2:5000", "", false},
		{"127.0.0.1:5000", "203.0.113.9", false}, // via a proxy on the box
		{"203.0.113.9:5000", "", false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", nil)
		req.RemoteAddr = c.remote
		if c.xff != "" {
			req.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := setupAllowedFrom(req); got != c.want {
			t.Errorf("setupAllowedFrom(%s xff=%q) = %v, want %v", c.remote, c.xff, got, c.want)
		}
	}
}

// Redaction does not depend on looking anyone up: any actor that is not one
// of the controller's own names is shown as "operator", so a deleted user's
// name never reaches the public feed either.
func TestPublicActor(t *testing.T) {
	for _, keep := range []string{"", "system", "api", "camera", "schedule", "safety_supervisor", "manual_touch"} {
		if got := publicActor(keep); got != keep {
			t.Errorf("publicActor(%q) = %q, want unchanged", keep, got)
		}
	}
	for _, person := range []string{"austin-test", "a-former-grower", "Steward"} {
		if got := publicActor(person); got != "operator" {
			t.Errorf("publicActor(%q) = %q, want operator", person, got)
		}
	}
}
