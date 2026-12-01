package eventlog

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/bus"
	"propagation-controller/internal/storage"
)

func testRepo(t *testing.T) (*storage.EventRepo, func()) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "ev.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return storage.NewEventRepo(db), func() { db.Close() }
}

// logLines decodes each JSON line zerolog wrote.
func logLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad log line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// Each level writes its own system_events level name and the matching
// zerolog level.
func TestLevelsWriteRowAndMirror(t *testing.T) {
	repo, _ := testRepo(t)
	var buf bytes.Buffer
	l := New(zerolog.New(&buf), repo, nil)

	l.Info("boot", "started", "", nil)
	l.Warn(EventMoistureBlocked, "blocked", "scheduler", nil)
	l.Error(EventCycleFailed, "failed", "", nil)

	rows, err := repo.List(storage.EventFilter{})
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows = %+v (%v)", rows, err)
	}
	// Newest first.
	want := []struct{ level, typ, msg string }{
		{"error", EventCycleFailed, "failed"},
		{"warning", EventMoistureBlocked, "blocked"},
		{"info", "boot", "started"},
	}
	for i, w := range want {
		if rows[i].Level != w.level || rows[i].EventType != w.typ || rows[i].Message != w.msg {
			t.Errorf("row %d = %+v, want %+v", i, rows[i], w)
		}
	}

	lines := logLines(t, &buf)
	if len(lines) != 3 {
		t.Fatalf("log lines = %d, want 3: %s", len(lines), buf.String())
	}
	for i, w := range []struct{ level, typ, msg string }{
		{"info", "boot", "started"}, {"warn", EventMoistureBlocked, "blocked"}, {"error", EventCycleFailed, "failed"},
	} {
		if lines[i]["level"] != w.level || lines[i]["event_type"] != w.typ || lines[i]["message"] != w.msg {
			t.Errorf("log %d = %v, want %+v", i, lines[i], w)
		}
	}
}

// An empty actor and empty details are stored as NULL and left off the log
// line; given ones are stored as JSON and mirrored as a raw JSON object.
func TestActorAndDetails(t *testing.T) {
	repo, _ := testRepo(t)
	var buf bytes.Buffer
	l := New(zerolog.New(&buf), repo, nil)

	l.Info("plain", "m", "", map[string]any{})
	l.Info("rich", "m", "austin", map[string]any{DetailZone: "zone_1", "seconds": 60})

	rows, _ := repo.List(storage.EventFilter{})
	rich, plain := rows[0], rows[1]
	if plain.Actor != nil || plain.DetailsJSON != nil {
		t.Errorf("plain row = actor %v details %v, want both NULL", plain.Actor, plain.DetailsJSON)
	}
	if rich.Actor == nil || *rich.Actor != "austin" || rich.DetailsJSON == nil {
		t.Fatalf("rich row = %+v", rich)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(*rich.DetailsJSON), &d); err != nil || d["zone"] != "zone_1" || d["seconds"] != float64(60) {
		t.Errorf("details_json = %s (%v)", *rich.DetailsJSON, err)
	}

	lines := logLines(t, &buf)
	if _, ok := lines[0]["actor"]; ok {
		t.Errorf("plain log line has actor: %v", lines[0])
	}
	if _, ok := lines[0]["details"]; ok {
		t.Errorf("plain log line has details: %v", lines[0])
	}
	det, ok := lines[1]["details"].(map[string]any)
	if lines[1]["actor"] != "austin" || !ok || det["zone"] != "zone_1" {
		t.Errorf("rich log line = %v, want actor and nested details object", lines[1])
	}
}

// With a hub, every event is published as "system_event" with its fields.
func TestPublishesToHub(t *testing.T) {
	repo, _ := testRepo(t)
	hub := bus.New()
	ch, cancel := hub.Subscribe()
	defer cancel()
	l := New(zerolog.Nop(), repo, hub)

	before := time.Now().UTC().Add(-time.Second)
	details := map[string]any{DetailLockout: "reservoir_low"}
	l.Warn(EventSafetyLockout, "reservoir low", "safety", details)

	select {
	case ev := <-ch:
		if ev.Type != "system_event" {
			t.Fatalf("type = %q", ev.Type)
		}
		p, ok := ev.Payload.(SystemEvent)
		if !ok {
			t.Fatalf("payload %T", ev.Payload)
		}
		if p.Level != "warning" || p.EventType != EventSafetyLockout || p.Message != "reservoir low" || p.Actor != "safety" {
			t.Errorf("payload = %+v", p)
		}
		if p.Details[DetailLockout] != "reservoir_low" {
			t.Errorf("details = %v", p.Details)
		}
		if p.OccurredAt.Location() != time.UTC || p.OccurredAt.Before(before) {
			t.Errorf("occurred_at = %v", p.OccurredAt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event published")
	}
}

// A nil hub (tests and tools) is fine: the row is still written.
func TestNilHubStillWritesRow(t *testing.T) {
	repo, _ := testRepo(t)
	l := New(zerolog.Nop(), repo, nil)
	l.Error("x", "still logged", "", nil)
	rows, _ := repo.List(storage.EventFilter{})
	if len(rows) != 1 || rows[0].Message != "still logged" {
		t.Fatalf("rows = %+v", rows)
	}
}

// If the row cannot be written the failure is logged, and the event is still
// mirrored to the process log and published.
func TestPersistFailureIsLoggedAndEventStillFlows(t *testing.T) {
	repo, closeDB := testRepo(t)
	closeDB()
	var buf bytes.Buffer
	hub := bus.New()
	ch, cancel := hub.Subscribe()
	defer cancel()
	l := New(zerolog.New(&buf), repo, hub)

	l.Warn("relay_fault", "relay gone", "", nil)

	lines := logLines(t, &buf)
	if len(lines) != 2 {
		t.Fatalf("log lines = %d, want persist error + event: %s", len(lines), buf.String())
	}
	if lines[0]["level"] != "error" || lines[0]["message"] != "failed to persist system event" || lines[0]["event_type"] != "relay_fault" || lines[0]["error"] == nil {
		t.Errorf("persist error line = %v", lines[0])
	}
	if lines[1]["message"] != "relay gone" {
		t.Errorf("event line = %v", lines[1])
	}
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Error("event not published after persist failure")
	}
}

// Record stores the row at the given level and returns its id.
func TestRecordReturnsTheRowID(t *testing.T) {
	repo, _ := testRepo(t)
	l := New(zerolog.Nop(), repo, nil)
	first, err := l.Record("info", "vision", "one", "vision", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.Record("warning", "vision_alert", "two", "camera", map[string]any{"camera": "shelf-2"})
	if err != nil || second <= first {
		t.Fatalf("ids %d then %d (%v)", first, second, err)
	}
	rows, _ := repo.List(storage.EventFilter{})
	if len(rows) != 2 || rows[0].ID != second || rows[0].Level != "warning" || rows[1].ID != first {
		t.Errorf("rows = %+v", rows)
	}
}
