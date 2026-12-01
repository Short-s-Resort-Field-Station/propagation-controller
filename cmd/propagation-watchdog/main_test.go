package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"propagation-controller/internal/watchdog"
)

func healthServer(status int, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
}

func TestCheckHealth(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"healthy", 200, `{"database":"ok","relay_controller":"online"}`, true},
		{"simulated relays count as healthy", 200, `{"database":"ok","relay_controller":"simulated"}`, true},
		{"degraded modbus is still alive", 200, `{"database":"ok","relay_controller":"online","modbus_bus":"error"}`, true},
		{"database error", 200, `{"database":"error","relay_controller":"online"}`, false},
		{"HTTP error", 500, `{}`, false},
		{"unreadable body", 200, `not json`, false},
	}
	for _, c := range cases {
		srv := healthServer(c.status, c.body)
		if got := checkHealth(srv.Client(), srv.URL, watchdog.NewRelayMonitor(3)); got != c.want {
			t.Errorf("%s: checkHealth = %v, want %v", c.name, got, c.want)
		}
		srv.Close()
	}
}

// An unreachable relay board is tolerated twice and fails on the third
// consecutive reading, then recovers as soon as it is reachable again.
func TestCheckHealthRelayNeedsThreeBadReadings(t *testing.T) {
	bad := healthServer(200, `{"database":"ok","relay_controller":"offline"}`)
	defer bad.Close()
	good := healthServer(200, `{"database":"ok","relay_controller":"online"}`)
	defer good.Close()
	m := watchdog.NewRelayMonitor(3)
	for i, want := range []bool{true, true, false, false} {
		if got := checkHealth(bad.Client(), bad.URL, m); got != want {
			t.Fatalf("bad reading %d: %v, want %v", i+1, got, want)
		}
	}
	if !checkHealth(good.Client(), good.URL, m) {
		t.Fatal("a reachable board should be healthy again at once")
	}
}

func TestCheckHealthUnreachable(t *testing.T) {
	srv := healthServer(200, `{}`)
	url := srv.URL
	srv.Close()
	if checkHealth(http.DefaultClient, url, watchdog.NewRelayMonitor(3)) {
		t.Fatal("a daemon that does not answer is not healthy")
	}
}
