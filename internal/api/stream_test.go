package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"propagation-controller/internal/auth"
)

type sseFrame struct {
	event string
	data  map[string]any
}

// openStream connects to /events/stream and returns its frames on a
// channel. The httptest server listens on loopback, which is the rack
// console; anonymous adds a proxy header so the caller is a visitor.
func openStream(t *testing.T, srv *httptest.Server, anonymous bool) (*http.Response, <-chan sseFrame) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/events/stream", nil)
	if anonymous {
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })

	rd := bufio.NewReader(resp.Body)
	// The stream subscribes before it writes the "connected" comment, so
	// anything published after this line is read arrives on the stream.
	first, err := rd.ReadString('\n')
	if err != nil || !strings.HasPrefix(first, ": connected ") {
		t.Fatalf("first line %q: %v", first, err)
	}

	frames := make(chan sseFrame, 64)
	go func() {
		defer close(frames)
		var fr sseFrame
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				fr.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &fr.data)
			case line == "" && fr.event != "":
				frames <- fr
				fr = sseFrame{}
			}
		}
	}()
	return resp, frames
}

// nextSystemEvent waits for the next system_event frame of the given type,
// skipping the sensor readings and relay frames the unit publishes on its own.
func nextSystemEvent(t *testing.T, frames <-chan sseFrame, typ string) map[string]any {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case fr, ok := <-frames:
			if !ok {
				t.Fatalf("stream closed before a %s event", typ)
			}
			if fr.event == "system_event" && fr.data["event_type"] == typ {
				return fr.data
			}
		case <-deadline:
			t.Fatalf("no %s event within 5 s", typ)
		}
	}
}

func TestEventStreamHeadersAndFrames(t *testing.T) {
	f := newFullServer(t)
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	resp, frames := openStream(t, srv, false)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream response: %d %v", resp.StatusCode, resp.Header)
	}
	f.eventLog.Warn("test_event", "hello stream", "system", map[string]any{"n": 1})
	ev := nextSystemEvent(t, frames, "test_event")
	if ev["message"] != "hello stream" || ev["level"] != "warning" || ev["actor"] != "system" {
		t.Fatalf("frame: %v", ev)
	}
	// Other event types are framed under their own name.
	f.hub.Publish("custom_thing", map[string]any{"x": 1})
	deadline := time.After(5 * time.Second)
	for {
		select {
		case fr := <-frames:
			if fr.event == "custom_thing" {
				if fr.data["x"] != float64(1) {
					t.Fatalf("custom frame: %v", fr.data)
				}
				return
			}
		case <-deadline:
			t.Fatal("no custom_thing frame within 5 s")
		}
	}
}

func TestEventStreamRedactsForVisitors(t *testing.T) {
	f := newFullServer(t)
	const steward = "steward-test"
	f.signIn(t, steward, auth.RoleAdmin)
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	_, anon := openStream(t, srv, true)
	_, rackFrames := openStream(t, srv, false)

	f.eventLog.Info("user_signed_in", steward+" signed in", steward, nil)
	f.eventLog.Info("settings_updated", "settings updated", steward, map[string]any{"key": "safety"})
	f.eventLog.Warn("vision_alert", "M-07 lost 3 plants", "camera", map[string]any{"batch": "M-07"})

	ev := nextSystemEvent(t, anon, "user_signed_in")
	if ev["message"] != "an operator signed in" || ev["actor"] != "operator" || ev["details"] != nil {
		t.Fatalf("visitor sign-in frame: %v", ev)
	}
	ev = nextSystemEvent(t, anon, "settings_updated")
	if ev["actor"] != "operator" || ev["message"] != "settings updated" {
		t.Fatalf("visitor admin-change frame: %v", ev)
	}
	ev = nextSystemEvent(t, anon, "vision_alert")
	if ev["actor"] != "camera" || ev["details"] != nil || !strings.Contains(ev["message"].(string), "sign in") {
		t.Fatalf("visitor camera frame: %v", ev)
	}

	ev = nextSystemEvent(t, rackFrames, "user_signed_in")
	if ev["message"] != steward+" signed in" || ev["actor"] != steward {
		t.Fatalf("rack sign-in frame: %v", ev)
	}
	ev = nextSystemEvent(t, rackFrames, "vision_alert")
	if ev["message"] != "M-07 lost 3 plants" {
		t.Fatalf("rack camera frame: %v", ev)
	}
}
