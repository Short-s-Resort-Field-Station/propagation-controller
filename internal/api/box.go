package api

import (
	"net/http"

	"propagation-controller/internal/box"
)

// handleBox implements GET /api/v1/system/box: the control box's network,
// build, uptime, disk and temperature (see internal/box). Signed-in callers
// only: the network name and LAN address are nobody else's business, and
// unlike the rest of the read API this is served to the open internet
// through the tunnel.
func (s *Server) handleBox(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, box.Read(r.Context(), s.Simulation, s.startedAt))
}
