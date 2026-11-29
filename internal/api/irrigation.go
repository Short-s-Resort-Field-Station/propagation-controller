package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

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

func (s *Server) zoneView(z storage.Zone) zoneView {
	v := zoneView{Zone: z, State: "disabled", Config: json.RawMessage(z.ConfigJSON)}
	v.ConfigJSON = "" // avoid duplicating raw JSON as a string field
	if z.Enabled {
		v.State = s.irrigation.ZoneState(z.ZoneKey)
	}
	if lw, err := s.cycles.LastWateringForZone(z.ID); err == nil && lw != nil {
		v.LastWatering = lw
	}
	if last, err := s.cycles.LastForZone(z.ID); err == nil && last != nil {
		v.LastCycle = last
	}
	if z.SoilSensorKey != nil {
		if latest, err := s.readings.Latest(*z.SoilSensorKey); err == nil && latest != nil {
			v.LatestValues = map[string]any{"moisture": latest.Value, "read_at": latest.ReadAt}
		}
	}
	return v
}

func (s *Server) handleListZones(w http.ResponseWriter, r *http.Request) {
	zones, err := s.zones.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]zoneView, 0, len(zones))
	for _, z := range zones {
		views = append(views, s.zoneView(z))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"zones":  views,
		"engine": s.irrigation.Status(),
	})
}

func (s *Server) handleGetZone(w http.ResponseWriter, r *http.Request) {
	zone, err := s.zones.GetByKey(chi.URLParam(r, "zone_key"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if zone == nil {
		writeError(w, http.StatusNotFound, "unknown zone")
		return
	}
	writeJSON(w, http.StatusOK, s.zoneView(*zone))
}

type zonePatch struct {
	Name              *string  `json:"name"`
	Enabled           *bool    `json:"enabled"`
	SoilSensorKey     *string  `json:"soil_sensor_key"`
	MaxFloodSeconds   *int     `json:"max_flood_seconds"`
	MaxPumpSeconds    *int     `json:"max_pump_seconds"`
	MinReservoirLevel *float64 `json:"min_reservoir_level"`
	DefaultRunSeconds *int     `json:"default_run_seconds"`
	DrainSeconds      *int     `json:"drain_seconds"`
	PurgeDelaySeconds *int     `json:"purge_delay_seconds"`
	PurgeSeconds      *int     `json:"purge_seconds"`
	TargetMoisture    *float64 `json:"target_moisture"`
	Species           *string  `json:"species"`
	SpeciesLatin      *string  `json:"species_latin"`
	Species2          *string  `json:"species2"`
	Species2Latin     *string  `json:"species2_latin"`
	// The whole species list (2026-11-28). When sent it replaces the shelf's
	// species; an empty list clears them.
	SpeciesList *[]irrigation.SpeciesEntry `json:"species_list"`
	// change 3 (species profiles): monitoring-only EC/temp target ranges +
	// applied-profile linkage. A range field set to 0 clears that bound.
	ECMin       *float64 `json:"ec_min"`
	ECMax       *float64 `json:"ec_max"`
	TempMinF    *float64 `json:"temp_min_f"`
	TempMaxF    *float64 `json:"temp_max_f"`
	SpeciesID   *string  `json:"species_id"`
	ProfileID   *int64   `json:"profile_id"`
	ProfileName *string  `json:"profile_name"`
	Stage       *string  `json:"stage"`
}

func (s *Server) handlePatchZone(w http.ResponseWriter, r *http.Request) {
	zone, err := s.zones.GetByKey(chi.URLParam(r, "zone_key"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if zone == nil {
		writeError(w, http.StatusNotFound, "unknown zone")
		return
	}
	var p zonePatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if p.Name != nil {
		zone.Name = *p.Name
	}
	if p.Enabled != nil {
		zone.Enabled = *p.Enabled
	}
	if p.SoilSensorKey != nil {
		if *p.SoilSensorKey == "" {
			zone.SoilSensorKey = nil
		} else {
			zone.SoilSensorKey = p.SoilSensorKey
		}
	}
	if p.MaxFloodSeconds != nil {
		if *p.MaxFloodSeconds < 5 {
			writeError(w, http.StatusBadRequest, "max_flood_seconds must be >= 5")
			return
		}
		zone.MaxFloodSeconds = *p.MaxFloodSeconds
	}
	if p.MaxPumpSeconds != nil {
		if *p.MaxPumpSeconds < 5 {
			writeError(w, http.StatusBadRequest, "max_pump_seconds must be >= 5")
			return
		}
		zone.MaxPumpSeconds = *p.MaxPumpSeconds
	}
	if p.MinReservoirLevel != nil {
		zone.MinReservoirLevel = p.MinReservoirLevel
	}

	var cfg irrigation.ZoneConfig
	json.Unmarshal([]byte(zone.ConfigJSON), &cfg)
	if p.DefaultRunSeconds != nil {
		cfg.DefaultRunSeconds = *p.DefaultRunSeconds
	}
	if p.DrainSeconds != nil {
		// A negative value would leave the valve with no backstop timer.
		if *p.DrainSeconds < 0 || *p.DrainSeconds > irrigation.MaxDrainSeconds {
			writeError(w, http.StatusBadRequest, "drain_seconds must be between 0 and 3600")
			return
		}
		cfg.DrainSeconds = *p.DrainSeconds
	}
	// Post-drain purge (Austin, 2026-11-11): valve re-open after the drain.
	if p.PurgeDelaySeconds != nil {
		if *p.PurgeDelaySeconds < 0 || *p.PurgeDelaySeconds > irrigation.MaxPurgeDelaySeconds {
			writeError(w, http.StatusBadRequest, "purge_delay_seconds must be between 0 and 86400")
			return
		}
		cfg.PurgeDelaySeconds = *p.PurgeDelaySeconds
	}
	if p.PurgeSeconds != nil {
		if *p.PurgeSeconds < 0 || *p.PurgeSeconds > irrigation.MaxPurgeSeconds {
			writeError(w, http.StatusBadRequest, "purge_seconds must be between 0 and 600 (0 disables)")
			return
		}
		cfg.PurgeSeconds = *p.PurgeSeconds
	}
	if p.TargetMoisture != nil {
		if *p.TargetMoisture <= 0 {
			cfg.TargetMoisture = nil // 0 or negative clears the target
		} else {
			cfg.TargetMoisture = p.TargetMoisture
		}
	}
	if p.SpeciesList != nil {
		list, err := cleanSpeciesList(*p.SpeciesList)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		cfg.SetSpecies(list)
	} else if p.Species != nil || p.SpeciesLatin != nil || p.Species2 != nil || p.Species2Latin != nil {
		// An older client setting the two slots: change those two, keep any
		// further species after them.
		list := cfg.AllSpecies()
		for len(list) < 2 {
			list = append(list, irrigation.SpeciesEntry{})
		}
		if p.Species != nil {
			list[0].Name = *p.Species
		}
		if p.SpeciesLatin != nil {
			list[0].Latin = *p.SpeciesLatin
		}
		if p.Species2 != nil {
			list[1].Name = *p.Species2 // empty string clears the second specimen
		}
		if p.Species2Latin != nil {
			list[1].Latin = *p.Species2Latin
		}
		clean, _ := cleanSpeciesList(list)
		cfg.SetSpecies(clean)
	}
	// change 3: EC/temp target ranges (monitoring only). A 0 (or negative)
	// bound clears it, so a range can be removed as well as set.
	clearable := func(dst **float64, v *float64) {
		if v == nil {
			return
		}
		if *v <= 0 {
			*dst = nil
		} else {
			nv := *v
			*dst = &nv
		}
	}
	clearable(&cfg.ECMin, p.ECMin)
	clearable(&cfg.ECMax, p.ECMax)
	clearable(&cfg.TempMinF, p.TempMinF)
	clearable(&cfg.TempMaxF, p.TempMaxF)
	if p.SpeciesID != nil {
		cfg.SpeciesID = *p.SpeciesID
	}
	if p.ProfileID != nil {
		cfg.ProfileID = *p.ProfileID
	}
	if p.ProfileName != nil {
		cfg.ProfileName = *p.ProfileName
	}
	if p.Stage != nil {
		cfg.Stage = *p.Stage
	}
	body, _ := json.Marshal(cfg)
	zone.ConfigJSON = string(body)

	if err := s.zones.Update(*zone); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.eventLog.Info("zone_config_updated", "irrigation zone "+zone.ZoneKey+" updated", "api", nil)
	writeJSON(w, http.StatusOK, s.zoneView(*zone))
}

// cleanSpeciesList trims names, drops blanks and repeats, and bounds the list.
func cleanSpeciesList(in []irrigation.SpeciesEntry) ([]irrigation.SpeciesEntry, error) {
	out := []irrigation.SpeciesEntry{}
	seen := map[string]bool{}
	for _, e := range in {
		e.Name, e.Latin = strings.TrimSpace(e.Name), strings.TrimSpace(e.Latin)
		if e.Name == "" || seen[strings.ToLower(e.Name)] {
			continue
		}
		if len(e.Name) > 80 || len(e.Latin) > 120 {
			return nil, fmt.Errorf("species name %q is too long", e.Name)
		}
		seen[strings.ToLower(e.Name)] = true
		out = append(out, e)
	}
	if len(out) > irrigation.MaxShelfSpecies {
		return nil, fmt.Errorf("a shelf can list at most %d species", irrigation.MaxShelfSpecies)
	}
	return out, nil
}

func (s *Server) handleRunZone(w http.ResponseWriter, r *http.Request) {
	zoneKey := chi.URLParam(r, "zone_key")
	var req struct {
		DurationSeconds int    `json:"duration_seconds"`
		Reason          string `json:"reason"`
		Actor           string `json:"actor"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	actor := req.Actor
	if actor == "" {
		actor = "api"
	}
	if !allowedActors[actor] {
		writeError(w, http.StatusBadRequest, "actor must be api, manual_web, or manual_touch")
		return
	}
	if req.DurationSeconds <= 0 {
		// A hand watering runs the shelf's own soak time: the moisture rule's
		// run_duration_seconds, which is the number Edit Shelf's "Soak" field
		// writes and the confirm dialog quotes. Until 2026-11-17 this used the
		// zone's default_run_seconds, which no screen edits, so Water Now ran a
		// different length from the automatic soak. That default is now only
		// the fallback for a shelf with no rule.
		if zone, err := s.zones.GetByKey(zoneKey); err == nil && zone != nil {
			if s.moisture != nil {
				if rule, err := s.moisture.GetByZoneID(zone.ID); err == nil && rule != nil && rule.RunDurationSeconds > 0 {
					req.DurationSeconds = rule.RunDurationSeconds
				}
			}
			if req.DurationSeconds <= 0 {
				var cfg irrigation.ZoneConfig
				json.Unmarshal([]byte(zone.ConfigJSON), &cfg)
				req.DurationSeconds = cfg.DefaultRunSeconds
			}
		}
		if req.DurationSeconds <= 0 {
			req.DurationSeconds = 60
		}
	}

	pos, err := s.irrigation.Enqueue(irrigation.Request{
		ZoneKey:         zoneKey,
		DurationSeconds: req.DurationSeconds,
		TriggerType:     actor,
		TriggerSource:   actor,
		Reason:          req.Reason,
	})
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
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
// purge: true (Austin, 2026-11-13) makes it a hand purge — the same valve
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
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}
	actor := req.Actor
	if actor == "" {
		actor = "api"
	}
	if !allowedActors[actor] {
		writeError(w, http.StatusBadRequest, "actor must be api, manual_web, or manual_touch")
		return
	}
	source := "drain"
	if req.Purge {
		source = "purge"
		if req.DurationSeconds == 0 {
			zone, err := s.zones.GetByKey(zoneKey)
			if err != nil || zone == nil {
				writeError(w, http.StatusNotFound, "zone not found")
				return
			}
			var zcfg irrigation.ZoneConfig
			json.Unmarshal([]byte(zone.ConfigJSON), &zcfg)
			if zcfg.PurgeSeconds <= 0 {
				writeError(w, http.StatusConflict, "purge is off for this zone (purge_seconds is 0)")
				return
			}
			req.DurationSeconds = min(zcfg.PurgeSeconds, irrigation.MaxPurgeSeconds)
		}
	}
	pos, err := s.irrigation.Enqueue(irrigation.Request{
		ZoneKey:         zoneKey,
		DurationSeconds: req.DurationSeconds,
		DrainOnly:       true,
		TriggerType:     actor,
		TriggerSource:   source,
		Reason:          req.Reason,
	})
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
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
	_ = json.NewDecoder(r.Body).Decode(&req)
	actor := req.Actor
	if actor == "" || !allowedActors[actor] {
		actor = "api"
	}
	if err := s.irrigation.Stop(zoneKey, actor); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopping"})
}

func (s *Server) handleListCycles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cycles, err := s.cycles.List(q.Get("zone"), parseIntOr(q.Get("limit"), 50))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cycles == nil {
		cycles = []storage.Cycle{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cycles": cycles})
}

func (s *Server) handleGetCycle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "cycle_id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "cycle_id must be an integer")
		return
	}
	cycle, err := s.cycles.Get(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cycle == nil {
		writeError(w, http.StatusNotFound, "unknown cycle")
		return
	}
	writeJSON(w, http.StatusOK, cycle)
}
