package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/storage"
)

type zoneView struct {
	storage.Zone
	State     string         `json:"state"` // running | queued | ready | disabled
	LastCycle *storage.Cycle `json:"last_cycle,omitempty"`
	// LastWatering is the last cycle that actually put water on the shelf
	// (pump time > 0). LastCycle may be a drain, a purge or a refused attempt.
	LastWatering *storage.Cycle  `json:"last_watering,omitempty"`
	LatestValues map[string]any  `json:"latest,omitempty"`
	Config       json.RawMessage `json:"config"`
}

// zoneView is a zone as the screens show it. For a caller not signed in,
// its cycles drop the person who asked for them.
func (s *Server) zoneView(r *http.Request, z storage.Zone) zoneView {
	v := zoneView{Zone: z, State: "disabled", Config: json.RawMessage(z.ConfigJSON)}
	v.ConfigJSON = "" // avoid duplicating raw JSON as a string field
	if z.Enabled {
		v.State = s.Irrigation.ZoneState(z.ZoneKey)
	}
	if lw, err := s.Cycles.LastWateringForZone(z.ID); err == nil && lw != nil {
		v.LastWatering = redactCycle(r, lw)
	}
	if last, err := s.Cycles.LastForZone(z.ID); err == nil && last != nil {
		v.LastCycle = redactCycle(r, last)
	}
	if z.SoilSensorKey != nil {
		if latest, err := s.Readings.Latest(*z.SoilSensorKey); err == nil && latest != nil {
			v.LatestValues = map[string]any{"moisture": latest.Value, "read_at": latest.ReadAt}
		}
	}
	return v
}

func (s *Server) handleListZones(w http.ResponseWriter, r *http.Request) {
	zones, err := s.Zones.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]zoneView, 0, len(zones))
	for _, z := range zones {
		views = append(views, s.zoneView(r, z))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"zones":  views,
		"engine": s.Irrigation.Status(),
	})
}

// zoneFromPath is the zone named by {zone_key}, or nil after answering 404
// (unknown) or 500.
func (s *Server) zoneFromPath(w http.ResponseWriter, r *http.Request) *storage.Zone {
	zone, err := s.Zones.GetByKey(chi.URLParam(r, "zone_key"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil
	}
	if zone == nil {
		writeError(w, http.StatusNotFound, "unknown zone")
		return nil
	}
	return zone
}

func (s *Server) handleGetZone(w http.ResponseWriter, r *http.Request) {
	zone := s.zoneFromPath(w, r)
	if zone == nil {
		return
	}
	writeJSON(w, http.StatusOK, s.zoneView(r, *zone))
}

func (s *Server) handlePatchZone(w http.ResponseWriter, r *http.Request) {
	zone := s.zoneFromPath(w, r)
	if zone == nil {
		return
	}
	var p irrigation.ZonePatch
	if err := readJSON(w, r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := irrigation.ApplyPatch(zone, p); err != nil {
		status := http.StatusInternalServerError // an unreadable stored config
		if errors.Is(err, irrigation.ErrInvalidRequest) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	if err := s.Zones.Update(*zone); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.EventLog.Info("zone_config_updated", "irrigation zone "+zone.ZoneKey+" updated", eventActor(r), nil)
	writeJSON(w, http.StatusOK, s.zoneView(r, *zone))
}

func (s *Server) handleRunZone(w http.ResponseWriter, r *http.Request) {
	zoneKey := chi.URLParam(r, "zone_key")
	var req struct {
		DurationSeconds int    `json:"duration_seconds"`
		Reason          string `json:"reason"`
		Actor           string `json:"actor"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	actor, ok := startActor(req.Actor)
	if !ok {
		writeError(w, http.StatusBadRequest, badActor)
		return
	}
	run := irrigation.Request{
		ZoneKey:         zoneKey,
		DurationSeconds: max(req.DurationSeconds, 0), // none given: the shelf's soak time
		TriggerType:     actor,
		TriggerSource:   actor,
		Reason:          req.Reason,
		RequestedBy:     requestedBy(r),
	}
	if err := s.Irrigation.ApplyDefaults(&run); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	pos, err := s.Irrigation.Enqueue(run)
	if err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	req.DurationSeconds = run.DurationSeconds
	status := "started"
	if pos > 1 {
		status = "queued"
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":           status,
		"queue_position":   pos,
		"zone_key":         zoneKey,
		"duration_seconds": req.DurationSeconds,
	})
}

// handleDrainZone opens a shelf's valve for its drain-back time with the pump
// locked off (touch-screen "Drain"). Same queue as watering: one shelf at a
// time. duration_seconds overrides the zone's drain_seconds; 0 = zone default.
// purge: true makes it a hand purge — the same valve
// re-open the engine does after a drain, for the zone's purge_seconds, tagged
// "purge" in the cycle history. Refused when the zone's purge is 0/off.
func (s *Server) handleDrainZone(w http.ResponseWriter, r *http.Request) {
	zoneKey := chi.URLParam(r, "zone_key")
	var req struct {
		DurationSeconds int    `json:"duration_seconds"`
		Purge           bool   `json:"purge"`
		Reason          string `json:"reason"`
		Actor           string `json:"actor"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	actor, ok := startActor(req.Actor)
	if !ok {
		writeError(w, http.StatusBadRequest, badActor)
		return
	}
	source := storage.SourceDrain
	if req.Purge {
		source = storage.SourcePurge
	}
	drain := irrigation.Request{
		ZoneKey:         zoneKey,
		DurationSeconds: req.DurationSeconds, // 0: the shelf's drain (or purge) time
		DrainOnly:       true,
		TriggerType:     actor,
		TriggerSource:   source,
		Reason:          req.Reason,
		RequestedBy:     requestedBy(r),
	}
	if err := s.Irrigation.ApplyDefaults(&drain); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	pos, err := s.Irrigation.Enqueue(drain)
	if err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	req.DurationSeconds = drain.DurationSeconds
	status := "started"
	if pos > 1 {
		status = "queued"
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": status, "queue_position": pos, "zone_key": zoneKey, "drain": true, "purge": req.Purge,
		"duration_seconds": req.DurationSeconds,
	})
}

func (s *Server) handleStopZone(w http.ResponseWriter, r *http.Request) {
	zoneKey := chi.URLParam(r, "zone_key")
	var req struct {
		Actor string `json:"actor"`
	}
	readOptionalJSON(w, r, &req)
	actor := stopActor(req.Actor)
	if err := s.Irrigation.Stop(r.Context(), zoneKey, actor); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopping"})
}

func (s *Server) handleListCycles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cycles, err := s.Cycles.List(q.Get("zone"), parseIntOr(q.Get("limit"), 50))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cycles == nil {
		cycles = []storage.Cycle{}
	}
	for i := range cycles {
		redactCycle(r, &cycles[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"cycles": cycles})
}

func (s *Server) handleGetCycle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "cycle_id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "cycle_id must be an integer")
		return
	}
	cycle, err := s.Cycles.Get(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cycle == nil {
		writeError(w, http.StatusNotFound, "unknown cycle")
		return
	}
	writeJSON(w, http.StatusOK, redactCycle(r, cycle))
}
