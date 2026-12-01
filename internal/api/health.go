package api

import (
	"net/http"
	"time"

	"propagation-controller/internal/version"
)

// handleHealth implements GET /api/v1/health (spec §15.1): database, relay
// board, Modbus bus and safety supervisor status, plus version and uptime.
// "status" is "degraded" when any of the first three is unhealthy.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbStatus := "ok"
	if err := s.DB.PingContext(r.Context()); err != nil {
		dbStatus = "error"
	}
	relayHealth := s.Manager.ControllerHealth(r.Context())
	busHealth := s.Sensors.BusHealth(r.Context())

	healthy := func(status string) bool { return status == "online" || status == "simulated" }
	status := "ok"
	if dbStatus != "ok" || !healthy(relayHealth.Status) || !healthy(busHealth.Status) {
		status = "degraded"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":            status,
		"version":           version.Version,
		"build":             version.Build,
		"uptime_seconds":    int(time.Since(s.startedAt).Seconds()),
		"database":          dbStatus,
		"relay_controller":  relayHealth.Status,
		"modbus_bus":        busHealth.Status,
		"safety_supervisor": s.Safety.HealthStatus(),
		"simulation":        s.Simulation,
	})
}
