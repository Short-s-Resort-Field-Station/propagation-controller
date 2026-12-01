package species

import (
	"encoding/json"
	"fmt"
)

// A species profile is a per-species, per-stage preset a grower dials in
// once and re-applies to a shelf: the moisture-control settings (active
// control) plus EC and temperature target ranges (monitoring only).

// ProfileRange is a monitoring-only target band.
type ProfileRange struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// ProfileSettings is the validated shape of a profile's settings object. Every
// field is optional so partial presets are allowed; the shape is stored (and
// returned) verbatim so it can grow without a migration.
type ProfileSettings struct {
	Moisture *struct {
		TriggerBelow           *float64 `json:"trigger_below"`
		RecoveredAbove         *float64 `json:"recovered_above"`
		RunDurationSeconds     *int     `json:"run_duration_seconds"`
		DrainSeconds           *int     `json:"drain_seconds"`
		MinimumIntervalMinutes *int     `json:"minimum_interval_minutes"`
		MaxCyclesPerDay        *int     `json:"max_cycles_per_day"`
	} `json:"moisture"`
	EC   *ProfileRange `json:"ec"`
	Temp *ProfileRange `json:"temp"`
}

// ValidateProfileSettings checks a profile's settings object: present,
// readable, and every range the right way round.
func ValidateProfileSettings(raw json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("settings is required")
	}
	var ps ProfileSettings
	if err := json.Unmarshal(raw, &ps); err != nil {
		return fmt.Errorf("invalid settings: %w", err)
	}
	if ps.EC != nil && ps.EC.Min >= ps.EC.Max {
		return fmt.Errorf("ec.min must be below ec.max")
	}
	if ps.Temp != nil && ps.Temp.Min >= ps.Temp.Max {
		return fmt.Errorf("temp.min must be below temp.max")
	}
	if ps.Moisture != nil && ps.Moisture.TriggerBelow != nil && ps.Moisture.RecoveredAbove != nil &&
		*ps.Moisture.RecoveredAbove <= *ps.Moisture.TriggerBelow {
		return fmt.Errorf("moisture.recovered_above must exceed moisture.trigger_below")
	}
	return nil
}
