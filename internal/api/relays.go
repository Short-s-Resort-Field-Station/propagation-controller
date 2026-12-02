package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
)

// maxManualPumpSeconds bounds a raw pump-on from the relay endpoint. Manual
// pump runs happen through the irrigation engine, which opens a valve first;
// this path exists for bench checks, where a minute is plenty.
const maxManualPumpSeconds = 60

var allowedActors = map[string]bool{
	"api":          true,
	"manual_web":   true,
	"manual_touch": true,
}

// The body's "actor" says which screen sent a command. Two rules:
//
//   - startActor, for commands that start something (a relay on, a run, a
//     drain): an unknown actor is a 400, so a typo is caught before water
//     moves.
//   - stopActor, for commands that stop or make safe (stop, all-off, e-stop,
//     reset, lights, shutdown): an unknown actor is recorded as "api" and
//     the command still runs. A stop must never fail on a label.
//
// Both treat an empty actor as "api".
func startActor(raw string) (string, bool) {
	if raw == "" {
		return "api", true
	}
	return raw, allowedActors[raw]
}

func stopActor(raw string) string {
	if !allowedActors[raw] {
		return "api"
	}
	return raw
}

// stopTimeout bounds a stop that no longer depends on the request staying open.
const stopTimeout = 30 * time.Second

const badActor = "actor must be api, manual_web, or manual_touch"

// makeSafe stops any cycle, then forces every relay off: irrigation first
// so the state machine does not fight the all-off. ctx carries the person
// who asked, if anyone did.
func (s *Server) makeSafe(ctx context.Context, actor, reason string) error {
	// A stop must run to the end even if the browser that asked goes away
	// half way through: keep who asked, drop the request's cancellation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	s.Irrigation.StopAll(ctx, actor)
	return s.Manager.AllOff(ctx, actor, reason)
}

func (s *Server) handleListRelays(w http.ResponseWriter, r *http.Request) {
	infos, err := s.Manager.Snapshot(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "relay controller unavailable: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"relays":     infos,
		"controller": s.Manager.ControllerHealth(r.Context()),
	})
}

func (s *Server) handleGetRelay(w http.ResponseWriter, r *http.Request) {
	channel, ok := parseChannel(w, r)
	if !ok {
		return
	}
	info, err := s.Manager.GetRelay(r.Context(), channel)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

type setRelayRequest struct {
	State          string `json:"state"`
	Reason         string `json:"reason"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Actor          string `json:"actor"`
}

// handleSetRelay implements POST /api/v1/relays/{channel}/set (spec §15.4).
// timeout_seconds is enforced server-side: the relay turns itself off even if
// the client disappears.
func (s *Server) handleSetRelay(w http.ResponseWriter, r *http.Request) {
	channel, ok := parseChannel(w, r)
	if !ok {
		return
	}
	var req setRelayRequest
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	state := relay.State(req.State)
	if state != relay.On && state != relay.Off {
		writeError(w, http.StatusBadRequest, `state must be "on" or "off"`)
		return
	}
	if req.TimeoutSeconds < 0 {
		writeError(w, http.StatusBadRequest, "timeout_seconds must be >= 0")
		return
	}
	actor, ok := startActor(req.Actor)
	if !ok {
		writeError(w, http.StatusBadRequest, badActor)
		return
	}
	if state == relay.On {
		if channel == devices.PumpChannel &&
			(req.TimeoutSeconds < 1 || req.TimeoutSeconds > maxManualPumpSeconds) {
			// Never pump against a closed manifold with only the 31-minute
			// backstop to end it.
			writeError(w, http.StatusBadRequest,
				"pump-on requires timeout_seconds between 1 and 60; use the zone run endpoint for watering")
			return
		}
		if devices.IsWateringChannel(channel) {
			if active := s.Irrigation.Status().Active; active != nil {
				writeError(w, http.StatusConflict,
					"irrigation cycle active on "+active.ZoneKey+" — stop it before commanding valves or the pump directly")
				return
			}
		}
	}

	// The safety supervisor gates every relay-on command (spec §12); off is
	// always allowed.
	if err := s.Safety.Authorize(channel, state); err != nil {
		writeError(w, http.StatusLocked, err.Error())
		return
	}

	previous, err := s.Manager.SetRelay(r.Context(), channel, state, actor, req.Reason, req.TimeoutSeconds)
	if err != nil {
		writeError(w, http.StatusBadGateway, "relay command failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"channel":         channel,
		"previous_state":  previous,
		"state":           state,
		"timeout_seconds": req.TimeoutSeconds,
	})
}

func (s *Server) handleAllOff(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
		Actor  string `json:"actor"`
	}
	// Body is optional for all-off; it must work from a bare curl.
	readOptionalJSON(w, r, &req)
	actor := stopActor(req.Actor)
	reason := req.Reason
	if reason == "" {
		reason = "all-off requested"
	}
	if err := s.makeSafe(r.Context(), actor, reason); err != nil {
		writeError(w, http.StatusBadGateway, "all-off completed with errors: "+err.Error())
		return
	}
	s.EventLog.Info("relays_all_off", "all relays turned off", actor, eventlog.WithUser(nil, requestedBy(r)))
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func parseChannel(w http.ResponseWriter, r *http.Request) (int, bool) {
	channel, err := strconv.Atoi(chi.URLParam(r, "channel"))
	if err != nil || channel < 1 || channel > relay.NumChannels {
		writeError(w, http.StatusBadRequest, "channel must be an integer 1..8")
		return 0, false
	}
	return channel, true
}
