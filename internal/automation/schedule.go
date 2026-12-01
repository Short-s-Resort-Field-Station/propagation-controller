package automation

import (
	"encoding/json"
	"fmt"
	"time"

	"propagation-controller/internal/clock"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/storage"
)

// Scheduled irrigation: time-of-day rules from the schedules table.

// ScheduleRule is the rule_json payload for type=irrigation schedules.
type ScheduleRule struct {
	ZoneKey         string   `json:"zone_key"`
	StartTime       string   `json:"start_time"` // "HH:MM"
	DurationSeconds int      `json:"duration_seconds"`
	Days            []string `json:"days,omitempty"` // lowercase mon..sun; empty = daily
}

// Text is the stored form of the rule (schedules.rule_json).
func (r ScheduleRule) Text() string {
	b, _ := json.Marshal(r) // plain fields always encode
	return string(b)
}

func (r ScheduleRule) Validate() error {
	if r.ZoneKey == "" {
		return fmt.Errorf("zone_key is required")
	}
	if _, err := clock.ParseHHMM(r.StartTime); err != nil {
		return err
	}
	if r.DurationSeconds <= 0 {
		return fmt.Errorf("duration_seconds must be > 0")
	}
	return clock.ValidateDays(r.Days)
}

func (s *Service) evaluateSchedules(last, now time.Time, enabled map[string]bool) {
	rows, err := s.schedules.ListByType("irrigation")
	if err != nil {
		s.log.Error().Err(err).Msg("automation: cannot list irrigation schedules")
		return
	}
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		var rule ScheduleRule
		if err := json.Unmarshal([]byte(row.RuleJSON), &rule); err != nil {
			s.log.Error().Err(err).Str("schedule", row.ScheduleKey).Msg("automation: bad schedule rule")
			continue
		}
		if !enabled[rule.ZoneKey] {
			continue // shelf disabled — skip quietly
		}
		if !fires(rule, row.Timezone, last, now) {
			continue
		}
		pos, err := s.engine.Enqueue(irrigation.Request{
			ZoneKey:         rule.ZoneKey,
			DurationSeconds: rule.DurationSeconds,
			TriggerType:     storage.TriggerSchedule,
			TriggerSource:   row.ScheduleKey,
			Reason:          "scheduled irrigation " + row.ScheduleKey,
		})
		if err != nil {
			s.events.Warn("schedule_run_blocked",
				fmt.Sprintf("schedule %s could not run: %s", row.ScheduleKey, err.Error()),
				"schedule", map[string]any{"schedule": row.ScheduleKey, eventlog.DetailZone: rule.ZoneKey})
			continue
		}
		s.events.Info("schedule_run",
			fmt.Sprintf("schedule %s queued zone %s for %ds (position %d)",
				row.ScheduleKey, rule.ZoneKey, rule.DurationSeconds, pos),
			"schedule", map[string]any{"schedule": row.ScheduleKey, eventlog.DetailZone: rule.ZoneKey})
	}
}

// fires reports whether any minute boundary in (last, now] matches the rule.
func fires(rule ScheduleRule, timezone string, last, now time.Time) bool {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	target, err := clock.ParseHHMM(rule.StartTime)
	if err != nil {
		return false
	}
	// Walk minute boundaries from the first after `last` through `now`.
	m := last.In(loc).Truncate(time.Minute).Add(time.Minute)
	for ; !m.After(now.In(loc)); m = m.Add(time.Minute) {
		if m.Hour()*60+m.Minute() == target && clock.OnDay(rule.Days, m) {
			return true
		}
	}
	return false
}
