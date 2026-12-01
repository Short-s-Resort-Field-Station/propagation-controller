package automation

import (
	"encoding/json"
	"errors"

	"propagation-controller/internal/clock"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/fault"
	"propagation-controller/internal/storage"
)

// The "automation" and "maintenance" settings keys. The automation loop
// reads them every tick and PUT /settings validates and merges them, both
// through these types.

// WateringWindow gates moisture-triggered soaks to a local-time window,
// e.g. {"start":"07:45","end":"11:00"}.
type WateringWindow struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// Setting is the "automation" key.
type Setting struct {
	Enabled        bool            `json:"enabled"`
	WateringWindow *WateringWindow `json:"watering_window,omitempty"`
}

// Text is the stored form of the setting.
func (v Setting) Text() string {
	b, _ := json.Marshal(v) // a struct of strings and a bool always encodes
	return string(b)
}

// MaintenanceSetting is the "maintenance" key.
type MaintenanceSetting struct {
	Active bool `json:"active"`
}

// decodeSetting reads a stored "automation" value. readable is false when
// the whole value does not decode; then only "enabled" is taken from it (as
// the switch has always been read on its own), and an unreadable switch is
// off, which is the fail-safe.
func decodeSetting(raw string) (v Setting, readable bool) {
	if json.Unmarshal([]byte(raw), &v) == nil {
		return v, true
	}
	var e struct {
		Enabled bool `json:"enabled"`
	}
	if json.Unmarshal([]byte(raw), &e) != nil {
		return Setting{}, false
	}
	return Setting{Enabled: e.Enabled}, false
}

// decodeMaintenance reads a stored "maintenance" value; unreadable is off.
func decodeMaintenance(raw string) MaintenanceSetting {
	var v MaintenanceSetting
	_ = json.Unmarshal([]byte(raw), &v)
	return v
}

// MergeSetting validates a PUT value for the "automation" key and merges it
// into the stored one. The dashboard toggle sends only {"enabled": ...}, so
// an omitted watering_window keeps the stored window; {"start":"","end":""}
// clears it. It returns the value to store and whether automation was
// enabled before. A value that fails validation is an error and must not be
// stored: the automation loop treats anything unreadable as disabled.
func MergeSetting(stored string, raw []byte) (next Setting, wasEnabled bool, err error) {
	if err := json.Unmarshal(raw, &next); err != nil {
		return Setting{}, false, err
	}
	w := next.WateringWindow
	switch {
	case w != nil && w.Start == "" && w.End == "":
		next.WateringWindow = &WateringWindow{} // explicit clear, resolved below
	case w != nil:
		for _, t := range []string{w.Start, w.End} {
			if _, err := clock.ParseHHMM(t); err != nil {
				return Setting{}, false, errors.New("watering_window times must be HH:MM (24h)")
			}
		}
		if w.Start == w.End {
			return Setting{}, false, errors.New("watering_window start and end must differ")
		}
	}
	if stored != "" {
		prev, _ := decodeSetting(stored)
		wasEnabled = prev.Enabled
		if next.WateringWindow == nil {
			next.WateringWindow = prev.WateringWindow
		}
	}
	if next.WateringWindow != nil && next.WateringWindow.Start == "" {
		next.WateringWindow = nil
	}
	return next, wasEnabled, nil
}

// ParseMaintenance validates a PUT value for the "maintenance" key.
func ParseMaintenance(raw []byte) (MaintenanceSetting, error) {
	var v MaintenanceSetting
	err := json.Unmarshal(raw, &v)
	return v, err
}

// WasMaintenance reports whether a stored "maintenance" value was on.
func WasMaintenance(stored string) bool { return decodeMaintenance(stored).Active }

// ErrInvalidSetting refuses an "automation" or "maintenance" value that does
// not parse or validate.
var ErrInvalidSetting = fault.NewKind(fault.Invalid, "invalid setting")

// SaveMaintenance stores the "maintenance" switch the loop reads each tick,
// and logs who turned it on or off.
func SaveMaintenance(settings *storage.SettingsRepo, events *eventlog.Logger, raw []byte, actor string) error {
	v, err := ParseMaintenance(raw)
	if err != nil {
		return fault.Refuse(ErrInvalidSetting, "invalid maintenance config: %v", err)
	}
	cur, _, err := settings.Get("maintenance")
	if err != nil {
		return err
	}
	prev := WasMaintenance(cur)
	if err := settings.Set("maintenance", string(raw)); err != nil {
		return err
	}
	switch {
	case v.Active && !prev:
		events.Warn("maintenance_entered",
			"maintenance mode ON — irrigation automation suspended; lighting unaffected", actor, nil)
	case !v.Active && prev:
		events.Info("maintenance_exited",
			"maintenance mode OFF — irrigation automation resumed", actor, nil)
	}
	return nil
}

// SaveSetting validates and merges a change to the "automation" switch and
// its watering window (see MergeSetting), stores it, and logs a change of
// the switch.
func SaveSetting(settings *storage.SettingsRepo, events *eventlog.Logger, raw []byte, actor string) error {
	stored, _, err := settings.Get("automation")
	if err != nil {
		// Merging against a value that could not be read would drop the
		// stored watering window.
		return err
	}
	v, wasEnabled, err := MergeSetting(stored, raw)
	if err != nil {
		return fault.Refuse(ErrInvalidSetting, "invalid automation config: %v", err)
	}
	if err := settings.Set("automation", v.Text()); err != nil {
		return err
	}
	switch {
	case v.Enabled && !wasEnabled:
		events.Info("automation_enabled", "irrigation automation enabled", actor, nil)
	case !v.Enabled && wasEnabled:
		events.Warn("automation_disabled", "irrigation automation disabled", actor, nil)
	}
	return nil
}
