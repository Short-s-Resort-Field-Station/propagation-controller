package irrigation

import (
	"encoding/json"
	"fmt"
	"strings"

	"propagation-controller/internal/storage"
)

// ZonePatch is an edit to a shelf: its zone row and its config. A nil field
// is left as it is.
type ZonePatch struct {
	Name              *string  `json:"name"`
	Enabled           *bool    `json:"enabled"`
	SoilSensorKey     *string  `json:"soil_sensor_key"` // "" clears it
	MaxFloodSeconds   *int     `json:"max_flood_seconds"`
	MaxPumpSeconds    *int     `json:"max_pump_seconds"`
	MinReservoirLevel *float64 `json:"min_reservoir_level"`
	DefaultRunSeconds *int     `json:"default_run_seconds"`
	DrainSeconds      *int     `json:"drain_seconds"`
	PurgeDelaySeconds *int     `json:"purge_delay_seconds"`
	PurgeSeconds      *int     `json:"purge_seconds"`
	TargetMoisture    *float64 `json:"target_moisture"` // 0 or less clears it
	// The whole species list. When sent it replaces the shelf's species; an
	// empty list clears them.
	SpeciesList *[]SpeciesEntry `json:"species_list"`
	// Monitoring-only EC/temp target ranges and the applied profile. A range
	// bound of 0 or less clears that bound.
	ECMin       *float64 `json:"ec_min"`
	ECMax       *float64 `json:"ec_max"`
	TempMinF    *float64 `json:"temp_min_f"`
	TempMaxF    *float64 `json:"temp_max_f"`
	SpeciesID   *string  `json:"species_id"`
	ProfileID   *int64   `json:"profile_id"`
	ProfileName *string  `json:"profile_name"`
	Stage       *string  `json:"stage"`
}

// ApplyPatch checks p and applies it to z, row and config. A value out of
// range is an ErrInvalidRequest refusal and z is left as it was. A stored
// config that cannot be read is an error too: it is not rebuilt from zero
// values and saved over the original.
func ApplyPatch(z *storage.Zone, p ZonePatch) error {
	cfg, err := ConfigOf(z)
	if err != nil {
		return fmt.Errorf("zone config unreadable: %w", err)
	}
	next := *z
	if p.Name != nil {
		next.Name = *p.Name
	}
	if p.Enabled != nil {
		next.Enabled = *p.Enabled
	}
	if p.SoilSensorKey != nil {
		if *p.SoilSensorKey == "" {
			next.SoilSensorKey = nil
		} else {
			key := *p.SoilSensorKey
			next.SoilSensorKey = &key
		}
	}
	if p.MaxFloodSeconds != nil {
		if *p.MaxFloodSeconds < 5 {
			return refuse(ErrInvalidRequest, "max_flood_seconds must be >= 5")
		}
		next.MaxFloodSeconds = *p.MaxFloodSeconds
	}
	if p.MaxPumpSeconds != nil {
		if *p.MaxPumpSeconds < 5 {
			return refuse(ErrInvalidRequest, "max_pump_seconds must be >= 5")
		}
		next.MaxPumpSeconds = *p.MaxPumpSeconds
	}
	if p.MinReservoirLevel != nil {
		next.MinReservoirLevel = p.MinReservoirLevel
	}
	if err := cfg.apply(p); err != nil {
		return err
	}
	if err := SetConfig(&next, cfg); err != nil {
		return err
	}
	*z = next
	return nil
}

func (c *ZoneConfig) apply(p ZonePatch) error {
	if p.DefaultRunSeconds != nil {
		c.DefaultRunSeconds = *p.DefaultRunSeconds
	}
	if p.DrainSeconds != nil {
		// A negative value would leave the valve with no backstop timer.
		if *p.DrainSeconds < 0 || *p.DrainSeconds > MaxDrainSeconds {
			return refuse(ErrInvalidRequest, "drain_seconds must be between 0 and %d", MaxDrainSeconds)
		}
		c.DrainSeconds = *p.DrainSeconds
	}
	if p.PurgeDelaySeconds != nil {
		if *p.PurgeDelaySeconds < 0 || *p.PurgeDelaySeconds > MaxPurgeDelaySeconds {
			return refuse(ErrInvalidRequest, "purge_delay_seconds must be between 0 and %d", MaxPurgeDelaySeconds)
		}
		c.PurgeDelaySeconds = *p.PurgeDelaySeconds
	}
	if p.PurgeSeconds != nil {
		if *p.PurgeSeconds < 0 || *p.PurgeSeconds > MaxPurgeSeconds {
			return refuse(ErrInvalidRequest, "purge_seconds must be between 0 and %d (0 disables)", MaxPurgeSeconds)
		}
		c.PurgeSeconds = *p.PurgeSeconds
	}
	clearable(&c.TargetMoisture, p.TargetMoisture)
	if p.SpeciesList != nil {
		list, err := CleanSpeciesList(*p.SpeciesList)
		if err != nil {
			return err
		}
		c.SetSpecies(list)
	}
	clearable(&c.ECMin, p.ECMin)
	clearable(&c.ECMax, p.ECMax)
	clearable(&c.TempMinF, p.TempMinF)
	clearable(&c.TempMaxF, p.TempMaxF)
	if p.SpeciesID != nil {
		c.SpeciesID = *p.SpeciesID
	}
	if p.ProfileID != nil {
		c.ProfileID = *p.ProfileID
	}
	if p.ProfileName != nil {
		c.ProfileName = *p.ProfileName
	}
	if p.Stage != nil {
		c.Stage = *p.Stage
	}
	return nil
}

// clearable sets an optional bound: nil leaves it, 0 or less clears it.
func clearable(dst **float64, v *float64) {
	if v == nil {
		return
	}
	if *v <= 0 {
		*dst = nil
		return
	}
	nv := *v
	*dst = &nv
}

// SetConfig stores c as z's config_json; ConfigOf reads it back.
func SetConfig(z *storage.Zone, c ZoneConfig) error {
	body, err := json.Marshal(c)
	if err != nil {
		return err
	}
	z.ConfigJSON = string(body)
	return nil
}

// CleanSpeciesList trims names, drops blanks and repeats, and bounds the list.
func CleanSpeciesList(in []SpeciesEntry) ([]SpeciesEntry, error) {
	out := []SpeciesEntry{}
	seen := map[string]bool{}
	for _, e := range in {
		e.Name, e.Latin = strings.TrimSpace(e.Name), strings.TrimSpace(e.Latin)
		if e.Name == "" || seen[strings.ToLower(e.Name)] {
			continue
		}
		if len(e.Name) > 80 || len(e.Latin) > 120 {
			return nil, refuse(ErrInvalidRequest, "species name %q is too long", e.Name)
		}
		seen[strings.ToLower(e.Name)] = true
		out = append(out, e)
	}
	if len(out) > MaxShelfSpecies {
		return nil, refuse(ErrInvalidRequest, "a shelf can list at most %d species", MaxShelfSpecies)
	}
	return out, nil
}
