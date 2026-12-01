package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"

	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

func newSettingsServer(t *testing.T) (*Server, http.Handler, *storage.EventRepo) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatal(err)
	}
	events := storage.NewEventRepo(db)
	s := &Server{Deps: Deps{Settings: storage.NewSettingsRepo(db), EventLog: eventlog.New(zerolog.Nop(), events, nil),
		Log: zerolog.Nop()}}
	r := chi.NewRouter()
	r.Put("/settings", s.handlePutSettings)
	return s, r, events
}

func putSettings(h http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func countEvents(t *testing.T, events *storage.EventRepo, typ string) int {
	t.Helper()
	list, err := events.List(storage.EventFilter{EventType: typ, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func TestPutAutomationSetting(t *testing.T) {
	s, h, events := newSettingsServer(t)
	stored := func() string { v, _, _ := s.Settings.Get("automation"); return v }

	if w := putSettings(h, `{"automation":{"enabled":true,"watering_window":{"start":"07:45","end":"11:00"}}}`); w.Code != 200 {
		t.Fatalf("valid value: %d %s", w.Code, w.Body)
	}
	want := `{"enabled":true,"watering_window":{"start":"07:45","end":"11:00"}}`
	if got := stored(); got != want {
		t.Fatalf("stored %s, want %s", got, want)
	}
	if countEvents(t, events, "automation_enabled") != 1 {
		t.Error("turning automation on should log automation_enabled once")
	}

	for _, bad := range []string{
		`{"automation":"yes"}`,
		`{"automation":{"enabled":true,"watering_window":{"start":"7am","end":"11:00"}}}`,
		`{"automation":{"enabled":true,"watering_window":{"start":"09:00","end":"09:00"}}}`,
	} {
		if w := putSettings(h, bad); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, w.Code)
		}
		if got := stored(); got != want {
			t.Fatalf("a refused value changed the stored one: %s", got)
		}
	}

	// The dashboard toggle sends only "enabled": the window is kept.
	if w := putSettings(h, `{"automation":{"enabled":false}}`); w.Code != 200 {
		t.Fatalf("toggle: %d", w.Code)
	}
	if got := stored(); got != `{"enabled":false,"watering_window":{"start":"07:45","end":"11:00"}}` {
		t.Fatalf("an omitted window should keep the stored one, got %s", got)
	}
	if countEvents(t, events, "automation_disabled") != 1 {
		t.Error("turning automation off should log automation_disabled once")
	}
	// An empty window clears it.
	if w := putSettings(h, `{"automation":{"enabled":false,"watering_window":{"start":"","end":""}}}`); w.Code != 200 {
		t.Fatalf("clear: %d", w.Code)
	}
	if got := stored(); got != `{"enabled":false}` {
		t.Fatalf("window not cleared: %s", got)
	}
	if countEvents(t, events, "automation_disabled") != 1 {
		t.Error("no transition, so no second automation_disabled")
	}
}

func TestPutMaintenanceSetting(t *testing.T) {
	_, h, events := newSettingsServer(t)
	if w := putSettings(h, `{"maintenance":{"active":"on"}}`); w.Code != http.StatusBadRequest {
		t.Fatalf("malformed maintenance: %d, want 400", w.Code)
	}
	for i := 0; i < 2; i++ {
		if w := putSettings(h, `{"maintenance":{"active":true}}`); w.Code != 200 {
			t.Fatalf("on: %d", w.Code)
		}
	}
	if w := putSettings(h, `{"maintenance":{"active":false}}`); w.Code != 200 {
		t.Fatalf("off: %d", w.Code)
	}
	if n := countEvents(t, events, "maintenance_entered"); n != 1 {
		t.Errorf("maintenance_entered logged %d times, want 1", n)
	}
	if n := countEvents(t, events, "maintenance_exited"); n != 1 {
		t.Errorf("maintenance_exited logged %d times, want 1", n)
	}
}
