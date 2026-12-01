package api

import (
	"context"
	"net/http"
	"testing"

	"propagation-controller/internal/version"
)

type healthBody struct {
	Status           string `json:"status"`
	Version          string `json:"version"`
	Build            string `json:"build"`
	UptimeSeconds    *int   `json:"uptime_seconds"`
	Database         string `json:"database"`
	RelayController  string `json:"relay_controller"`
	ModbusBus        string `json:"modbus_bus"`
	SafetySupervisor string `json:"safety_supervisor"`
	Simulation       *bool  `json:"simulation"`
}

func getHealth(t *testing.T, f *fullServer) healthBody {
	t.Helper()
	w := f.call("GET", "/health", visitor, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("health: %d %s", w.Code, w.Body.String())
	}
	var h healthBody
	decode(t, w, &h)
	return h
}

func TestHealthFields(t *testing.T) {
	f := newFullServer(t)
	h := getHealth(t, f)
	if h.Status != "ok" || h.Database != "ok" || h.RelayController != "simulated" || h.ModbusBus != "simulated" ||
		h.SafetySupervisor != "running" {
		t.Fatalf("healthy unit: %+v", h)
	}
	if h.Version != version.Version || h.Build != version.Build {
		t.Fatalf("version %q/%q, want %q/%q", h.Version, h.Build, version.Version, version.Build)
	}
	if h.UptimeSeconds == nil || *h.UptimeSeconds < 0 || h.Simulation == nil || !*h.Simulation {
		t.Fatalf("uptime and simulation must be present: %+v", h)
	}
	// An e-stop shows on the supervisor line; it is not by itself "degraded".
	f.safety.EmergencyStop(context.Background(), "api", "test")
	if h := getHealth(t, f); h.SafetySupervisor != "emergency_stop" || h.Status != "ok" {
		t.Fatalf("after e-stop: %+v", h)
	}
}

func TestHealthDegraded(t *testing.T) {
	f := newFullServer(t)

	f.relay.Close()
	if h := getHealth(t, f); h.Status != "degraded" || h.RelayController != "offline" || h.ModbusBus != "simulated" {
		t.Fatalf("relay board offline: %+v", h)
	}
	f.relay.Open(context.Background())
	if h := getHealth(t, f); h.Status != "ok" {
		t.Fatalf("relay back: %+v", h)
	}

	f.modbus.SetFailing(true)
	if h := getHealth(t, f); h.Status != "degraded" || h.ModbusBus != "offline" || h.RelayController != "simulated" {
		t.Fatalf("bus failing: %+v", h)
	}
	f.modbus.SetFailing(false)
	if h := getHealth(t, f); h.Status != "ok" {
		t.Fatalf("bus back: %+v", h)
	}

	f.db.Close()
	if h := getHealth(t, f); h.Status != "degraded" || h.Database != "error" {
		t.Fatalf("database closed: %+v", h)
	}
}
