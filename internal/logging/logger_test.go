package logging

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// captureStderr swaps os.Stderr for a pipe while fn builds and uses a
// logger (New binds os.Stderr when it is called), then returns what was
// written.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = orig }()
	fn()
	w.Close()
	out, _ := io.ReadAll(r)
	return string(out)
}

func TestNewParsesLevel(t *testing.T) {
	for _, c := range []struct {
		in   string
		want zerolog.Level
	}{
		{"debug", zerolog.DebugLevel},
		{"warn", zerolog.WarnLevel},
		{"error", zerolog.ErrorLevel},
		{"info", zerolog.InfoLevel},
		{"loud", zerolog.InfoLevel}, // unknown falls back to info
	} {
		if got := New(c.in, false).GetLevel(); got != c.want {
			t.Errorf("New(%q) level = %v, want %v", c.in, got, c.want)
		}
	}
}

// The default output is one JSON object per line on stderr with a
// timestamp, and messages below the level are dropped.
func TestNewJSONToStderrWithTimestamp(t *testing.T) {
	out := captureStderr(t, func() {
		l := New("warn", false)
		l.Info().Msg("hidden")
		l.Warn().Str("zone", "zone_1").Msg("shown")
	})
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 {
		t.Fatalf("lines = %q, want only the warn line", out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &m); err != nil {
		t.Fatalf("not JSON: %q (%v)", lines[0], err)
	}
	if m["level"] != "warn" || m["message"] != "shown" || m["zone"] != "zone_1" || m["time"] == nil {
		t.Errorf("line = %v", m)
	}
}

// Pretty mode writes human console text, not JSON.
func TestNewPrettyIsConsoleText(t *testing.T) {
	out := captureStderr(t, func() {
		l := New("info", true)
		l.Info().Str("zone", "zone_1").Msg("hello")
	})
	if !strings.Contains(out, "hello") || !strings.Contains(out, "zone=") {
		t.Fatalf("pretty output = %q", out)
	}
	if json.Valid([]byte(strings.TrimSpace(out))) {
		t.Errorf("pretty output is JSON: %q", out)
	}
}
