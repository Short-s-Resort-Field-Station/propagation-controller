package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/automation"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// --- moisture control (spec addendum) ---

type moistureControlBody struct {
	Enabled                bool     `json:"enabled"`
	SensorKey              string   `json:"sensor_key"`
	TriggerBelow           float64  `json:"trigger_below"`
	RecoveredAbove         *float64 `json:"recovered_above"`
	RunDurationSeconds     int      `json:"run_duration_seconds"`
	MinimumIntervalMinutes int      `json:"minimum_interval_minutes"`
	MaxCyclesPerDay        *int     `json:"max_cycles_per_day"`
	SensorOfflineBehavior  string   `json:"sensor_offline_behavior"`
}

func (s *Server) handleGetMoistureControl(w http.ResponseWriter, r *http.Request) {
	zone := s.zoneFromPath(w, r)
	if zone == nil {
		return
	}
	rule, err := s.Moisture.GetByZoneID(zone.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rule == nil {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "zone_key": zone.ZoneKey})
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handlePutMoistureControl(w http.ResponseWriter, r *http.Request) {
	zone := s.zoneFromPath(w, r)
	if zone == nil {
		return
	}
	var body moistureControlBody
	if err := readJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	rule := storage.MoistureRule{
		ZoneID:                 zone.ID,
		Enabled:                body.Enabled,
		SensorKey:              body.SensorKey,
		TriggerBelow:           body.TriggerBelow,
		RecoveredAbove:         body.RecoveredAbove,
		RunDurationSeconds:     body.RunDurationSeconds,
		MinimumIntervalMinutes: body.MinimumIntervalMinutes,
		MaxCyclesPerDay:        body.MaxCyclesPerDay,
		SensorOfflineBehavior:  body.SensorOfflineBehavior,
	}
	if err := automation.ValidateRule(&rule, zone.MaxFloodSeconds); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Moisture.Upsert(rule); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.EventLog.Info("moisture_control_updated",
		"moisture control rule updated for zone "+zone.ZoneKey, eventActor(r),
		map[string]any{eventlog.DetailZone: zone.ZoneKey, "enabled": body.Enabled, "trigger_below": body.TriggerBelow})
	saved, err := s.Moisture.GetByZoneID(zone.ID)
	if !readBack(w, "rule", saved, err) {
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// --- schedules CRUD (spec §15.7) ---

type scheduleBody struct {
	ScheduleKey string                  `json:"schedule_key"`
	Name        string                  `json:"name"`
	Type        string                  `json:"type"`
	Enabled     bool                    `json:"enabled"`
	Timezone    string                  `json:"timezone"`
	Rule        automation.ScheduleRule `json:"rule"`
}

// prepareSchedule fills a schedule body's defaults (timezone, name) and
// checks it. A bad body answers 400 with the reason; a zone that cannot be
// read answers 500. ok is false when it has written the error.
func (s *Server) prepareSchedule(w http.ResponseWriter, b *scheduleBody) (ok bool) {
	bad := func(msg string) bool {
		writeError(w, http.StatusBadRequest, msg)
		return false
	}
	if b.ScheduleKey == "" {
		return bad("schedule_key is required")
	}
	if b.Type != "irrigation" {
		return bad(`type must be "irrigation" (lighting uses /api/v1/lighting/schedule)`)
	}
	if b.Timezone == "" {
		b.Timezone = "America/Chicago"
	}
	if err := b.Rule.Validate(); err != nil {
		return bad(err.Error())
	}
	zone, err := s.Zones.GetByKey(b.Rule.ZoneKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if zone == nil {
		return bad("rule.zone_key: unknown zone " + b.Rule.ZoneKey)
	}
	if b.Rule.DurationSeconds > zone.MaxFloodSeconds {
		return bad("rule.duration_seconds exceeds the zone's max flood duration")
	}
	if b.Name == "" {
		b.Name = b.ScheduleKey
	}
	return true
}

func (s *Server) upsertSchedule(w http.ResponseWriter, r *http.Request, b scheduleBody, status int) {
	if err := s.Schedules.Upsert(storage.ScheduleRow{ScheduleKey: b.ScheduleKey, Name: b.Name, Type: b.Type,
		Enabled: b.Enabled, Timezone: b.Timezone, RuleJSON: b.Rule.Text(), MissedRunPolicy: "skip"}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.EventLog.Info("schedule_updated", "schedule "+b.ScheduleKey+" saved", eventActor(r),
		map[string]any{"schedule": b.ScheduleKey, eventlog.DetailZone: b.Rule.ZoneKey, "enabled": b.Enabled})
	saved, err := s.Schedules.GetByKey(b.ScheduleKey)
	if !readBack(w, "schedule", saved, err) {
		return
	}
	writeJSON(w, status, saved)
}

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Schedules.ListByType("irrigation")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rows == nil {
		rows = []storage.ScheduleRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": rows})
}

func (s *Server) handleGetSchedule(w http.ResponseWriter, r *http.Request) {
	row, err := s.Schedules.GetByKey(chi.URLParam(r, "schedule_key"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if row == nil {
		writeError(w, http.StatusNotFound, "unknown schedule")
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var b scheduleBody
	if err := readJSON(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if !s.prepareSchedule(w, &b) {
		return
	}
	existing, err := s.Schedules.GetByKey(b.ScheduleKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing != nil {
		writeError(w, http.StatusConflict, "schedule "+b.ScheduleKey+" already exists (use PUT to update)")
		return
	}
	s.upsertSchedule(w, r, b, http.StatusCreated)
}

func (s *Server) handlePutSchedule(w http.ResponseWriter, r *http.Request) {
	var b scheduleBody
	if err := readJSON(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	b.ScheduleKey = chi.URLParam(r, "schedule_key")
	if !s.prepareSchedule(w, &b) {
		return
	}
	if !s.requireIrrigationSchedule(w, b.ScheduleKey) {
		return
	}
	s.upsertSchedule(w, r, b, http.StatusOK)
}

// requireIrrigationSchedule allows the /schedules routes to touch only
// irrigation schedules: the lights' and fans' rows belong to their own
// /lighting/schedule and /fans/schedule routes, which keep their shape.
// It answers 400 and returns false for any other type.
func (s *Server) requireIrrigationSchedule(w http.ResponseWriter, key string) bool {
	existing, err := s.Schedules.GetByKey(key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if existing != nil && existing.Type != "irrigation" {
		writeError(w, http.StatusBadRequest, "the "+key+" schedule is a "+existing.Type+
			" schedule; change it through its own page")
		return false
	}
	return true
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "schedule_key")
	existing, err := s.Schedules.GetByKey(key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "unknown schedule")
		return
	}
	if !s.requireIrrigationSchedule(w, key) {
		return
	}
	if err := s.Schedules.Delete(key); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.EventLog.Info("schedule_deleted", "schedule "+key+" deleted", eventActor(r), nil)
	w.WriteHeader(http.StatusNoContent)
}
