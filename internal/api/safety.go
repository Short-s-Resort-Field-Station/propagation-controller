package api

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
)

func (s *Server) handleSafetyStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Safety.Status(r.Context()))
}

func (s *Server) handleEmergencyStop(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
		Actor  string `json:"actor"`
	}
	// Body optional: an emergency stop must work from a bare curl.
	readOptionalJSON(w, r, &req)
	actor := stopActor(req.Actor)
	// An emergency stop is carried out in full even if the request is dropped.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), stopTimeout)
	defer cancel()
	s.Safety.EmergencyStop(ctx, actor, req.Reason)
	writeJSON(w, http.StatusOK, s.Safety.Status(r.Context()))
}

func (s *Server) handleSafetyReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor string `json:"actor"`
	}
	readOptionalJSON(w, r, &req)
	actor := stopActor(req.Actor)
	if err := s.Safety.Reset(r.Context(), actor); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.Safety.Status(r.Context()))
}

func (s *Server) handleListLockouts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"lockouts": s.Safety.Status(r.Context()).Lockouts})
}

func (s *Server) handleClearLockout(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "lockout_key")
	var req struct {
		Actor string `json:"actor"`
	}
	readOptionalJSON(w, r, &req)
	actor := stopActor(req.Actor)
	if err := s.Safety.ClearLockout(r.Context(), key, actor); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
