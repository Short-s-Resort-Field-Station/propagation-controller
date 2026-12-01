package api

import (
	"net/http"
	"time"

	"propagation-controller/internal/eventlog"
)

// handleSystemShutdown is the touch-screen power-down (hidden long-press on
// the masthead divider): stop any cycle, force every relay
// off, record who asked, answer, then power the controller off cleanly so a
// shop power cut is never the way this unit goes dark with a valve open.
// Admin-only (the kiosk is loopback = implicit admin).
func (s *Server) handleSystemShutdown(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor  string `json:"actor"`
		Reason string `json:"reason"`
	}
	readOptionalJSON(w, r, &req)
	actor := stopActor(req.Actor)
	reason := req.Reason
	if reason == "" {
		reason = "shutdown requested from the screen"
	}
	if err := s.makeSafe(r.Context(), actor, reason); err != nil {
		writeError(w, http.StatusBadGateway, "could not make the unit safe: "+err.Error())
		return
	}
	s.EventLog.Warn("system_shutdown_requested", "controller powering down: "+reason, actor,
		eventlog.WithUser(map[string]any{"poweroff": s.PowerOff != nil}, requestedBy(r)))
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "shutting_down", "poweroff": s.PowerOff != nil})
	if s.PowerOff == nil {
		return
	}
	go func() {
		time.Sleep(1500 * time.Millisecond) // let the response and the event log land
		if err := s.PowerOff(); err != nil {
			s.EventLog.Error("system_shutdown_failed", "poweroff command failed: "+err.Error(), "system", nil)
		}
	}()
}
