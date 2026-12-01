package irrigation

import (
	"encoding/json"
	"fmt"

	"propagation-controller/internal/storage"
)

// ZoneConfig is the per-zone config_json payload.
type ZoneConfig struct {
	DefaultRunSeconds int `json:"default_run_seconds"`
	// DrainSeconds keeps the shelf's valve open after the pump stops so the
	// tray drains back through the (now off) pump — the ebb-and-flow model
	// (a drain-back pump). The next shelf does
	// not start until this drain completes and the valve closes. Default 300 s
	// (5 min); adjustable per zone.
	DrainSeconds int `json:"drain_seconds"`
	// Post-drain purge: water keeps trickling out of the
	// pots for an hour after a drain-back and collects in the tray and the
	// fill/drain pipe. PurgeDelaySeconds after a flood's drain-back closes the
	// valve, the same valve re-opens for PurgeSeconds with the pump off, then
	// closes again. It runs through the normal one-shelf queue as a
	// drain-only cycle tagged "purge". PurgeSeconds 0 disables it.
	PurgeDelaySeconds int `json:"purge_delay_seconds"`
	PurgeSeconds      int `json:"purge_seconds"`
	// TargetMoisture ends flooding early once the zone's soil sensor reads
	// at or above this value. The run duration remains the hard cap.
	TargetMoisture *float64 `json:"target_moisture,omitempty"`
	// Specimen assignment (species catalog or free text): every species on
	// the shelf, in order. Migration 013 folded the older two fixed slots
	// (species / species2) into this list.
	SpeciesList []SpeciesEntry `json:"species_list,omitempty"`

	// Monitoring-only target RANGES (set from species profiles) — the unit
	// senses EC/temperature but does not control them. These drive the gauge
	// "happy band" and the Environmental time-in-range tracking; nil = no band.
	// EC is substrate conductivity in µS/cm (ZTS-3000 probe, register 2).
	ECMin    *float64 `json:"ec_min,omitempty"`
	ECMax    *float64 `json:"ec_max,omitempty"`
	TempMinF *float64 `json:"temp_min_f,omitempty"`
	TempMaxF *float64 `json:"temp_max_f,omitempty"`
	// Which saved profile is applied to this shelf (for display + "update the
	// profile from the current shelf"). SpeciesID matches the species catalog.
	SpeciesID   string `json:"species_id,omitempty"`
	ProfileID   int64  `json:"profile_id,omitempty"`
	ProfileName string `json:"profile_name,omitempty"`
	Stage       string `json:"stage,omitempty"`
}

// SpeciesEntry is one species housed on a shelf.
type SpeciesEntry struct {
	Name  string `json:"name"`
	Latin string `json:"latin,omitempty"`
}

// MaxShelfSpecies bounds how many species one shelf lists.
const MaxShelfSpecies = 12

// ConfigOf decodes a zone's config_json. An empty value is the zero config;
// a malformed one returns the zero config and the decode error, so callers
// decide whether to refuse (an edit must not overwrite it) or carry on with
// defaults (a cycle already under way).
func ConfigOf(z *storage.Zone) (ZoneConfig, error) {
	var c ZoneConfig
	if z == nil || z.ConfigJSON == "" {
		return c, nil
	}
	if err := json.Unmarshal([]byte(z.ConfigJSON), &c); err != nil {
		return ZoneConfig{}, fmt.Errorf("zone %s config_json: %w", z.ZoneKey, err)
	}
	return c, nil
}

// SoakSeconds is the length of a hand watering that names no duration: the
// shelf's moisture-rule soak time, which is the number Edit Shelf's "Soak"
// field writes and the confirm dialog quotes, so Water Now runs the same
// length as the automatic soak. A shelf with no rule falls back to its
// default_run_seconds, then to 60 s. zone and rule may be nil. The error
// reports an unreadable zone config; the fallback still applies.
func SoakSeconds(zone *storage.Zone, rule *storage.MoistureRule) (int, error) {
	if rule != nil && rule.RunDurationSeconds > 0 {
		return rule.RunDurationSeconds, nil
	}
	cfg, err := ConfigOf(zone)
	if cfg.DefaultRunSeconds > 0 {
		return cfg.DefaultRunSeconds, err
	}
	return 60, err
}

// configOrDefaults is ConfigOf for the engine's own paths: a malformed
// config is logged and the cycle runs on defaults, as it always has.
func (e *Engine) configOrDefaults(z *storage.Zone) ZoneConfig {
	c, err := ConfigOf(z)
	if err != nil {
		e.log.Warn().Err(err).Msg("zone config unreadable; using defaults")
	}
	return c
}

// SetSpecies replaces the shelf's species; an empty list clears them.
func (c *ZoneConfig) SetSpecies(list []SpeciesEntry) {
	if len(list) == 0 {
		list = nil
	}
	c.SpeciesList = list
}

// MaxDrainSeconds bounds a zone's drain_seconds and a drain-only request.
const MaxDrainSeconds = 3600

// Purge bounds: the valve re-open is a short flush (≤ 10 min) and the wait
// before it at most a day.
const (
	MaxPurgeSeconds      = 600
	MaxPurgeDelaySeconds = 86400
)
