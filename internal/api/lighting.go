package api

import (
	"net/http"

	"propagation-controller/internal/lighting"
)

func (s *Server) handleLightingStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Lighting.Status(r.Context()))
}

// --- circulation fans: the lighting scheduler bound to the fan relay ---

func (s *Server) handleFanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Fans.Status(r.Context()))
}
func (s *Server) handleFanOn(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Fans, lighting.ModeOn)
}
func (s *Server) handleFanOff(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Fans, lighting.ModeOff)
}

// handleFanAuto clears a manual fan override and hands the fans back to
// their schedule.
func (s *Server) handleFanAuto(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Fans, lighting.ModeAuto)
}

func (s *Server) handleFanOverride(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Fans, "")
}
func (s *Server) handleGetFanSchedule(w http.ResponseWriter, r *http.Request) {
	s.getSchedule(w, s.Fans, "no fan schedule configured")
}
func (s *Server) handlePutFanSchedule(w http.ResponseWriter, r *http.Request) {
	s.putSchedule(w, r, s.Fans)
}

type overrideRequest struct {
	Actor          string        `json:"actor"`
	ExpiresMinutes int           `json:"expires_minutes"`
	Mode           lighting.Mode `json:"mode"` // only used by /override
}

func (s *Server) scheduledSet(w http.ResponseWriter, r *http.Request, svc *lighting.Service, mode lighting.Mode) {
	var req overrideRequest
	readOptionalJSON(w, r, &req)
	actor := stopActor(req.Actor)
	if mode == "" {
		mode = req.Mode
	}
	if mode != lighting.ModeOn && mode != lighting.ModeOff && mode != lighting.ModeAuto {
		writeError(w, http.StatusBadRequest, `mode must be "on", "off", or "auto"`)
		return
	}
	if err := svc.SetOverride(r.Context(), mode, actor, req.ExpiresMinutes); err != nil {
		// The mode was accepted but the relay did not follow (safety block or
		// board fault): 409 with the reason, so the screen shows it.
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, svc.Status(r.Context()))
}

func (s *Server) handleLightingOn(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Lighting, lighting.ModeOn)
}

func (s *Server) handleLightingOff(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Lighting, lighting.ModeOff)
}

func (s *Server) handleLightingAuto(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Lighting, lighting.ModeAuto)
}

func (s *Server) handleLightingOverride(w http.ResponseWriter, r *http.Request) {
	s.scheduledSet(w, r, s.Lighting, "")
}

func (s *Server) handleGetLightingSchedule(w http.ResponseWriter, r *http.Request) {
	s.getSchedule(w, s.Lighting, "no lighting schedule configured")
}

func (s *Server) handlePutLightingSchedule(w http.ResponseWriter, r *http.Request) {
	s.putSchedule(w, r, s.Lighting)
}

func (s *Server) getSchedule(w http.ResponseWriter, svc *lighting.Service, missing string) {
	sch, err := svc.GetSchedule()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sch == nil {
		writeError(w, http.StatusNotFound, missing)
		return
	}
	writeJSON(w, http.StatusOK, sch)
}

func (s *Server) putSchedule(w http.ResponseWriter, r *http.Request, svc *lighting.Service) {
	var sch lighting.Schedule
	if err := readJSON(w, r, &sch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := svc.PutSchedule(sch, eventActor(r)); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sch)
}
