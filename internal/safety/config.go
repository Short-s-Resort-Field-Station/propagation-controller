package safety

import (
	"fmt"
)

// Config holds the operator-tunable safety limits, persisted in the settings
// table under the "safety" key and editable through the settings API.
type Config struct {
	MaxPumpRuntimeSeconds   int     `json:"max_pump_runtime_seconds"`
	MinReservoirLevel       float64 `json:"min_reservoir_level"`
	ReservoirSensorKey      string  `json:"reservoir_sensor_key"`
	ReservoirOfflineLockout bool    `json:"reservoir_offline_lockout"`
	SensorStaleAfterSeconds int     `json:"sensor_stale_after_seconds"`
	EstopIncludesLights     bool    `json:"estop_includes_lights"`
}

func DefaultConfig() Config {
	return Config{
		// Sized above the 30-minute max soak (largest pots) so the backstop
		// only fires when something is genuinely wrong.
		MaxPumpRuntimeSeconds:   1860,
		MinReservoirLevel:       20,
		ReservoirSensorKey:      "reservoir_level_level",
		ReservoirOfflineLockout: true,
		SensorStaleAfterSeconds: 60,
		EstopIncludesLights:     false,
	}
}

func (c Config) Validate() error {
	if c.MaxPumpRuntimeSeconds < 1 {
		return fmt.Errorf("max_pump_runtime_seconds must be >= 1")
	}
	if c.MinReservoirLevel < 0 {
		return fmt.Errorf("min_reservoir_level must be >= 0")
	}
	if c.SensorStaleAfterSeconds < 1 {
		return fmt.Errorf("sensor_stale_after_seconds must be >= 1")
	}
	if c.ReservoirSensorKey == "" {
		return fmt.Errorf("reservoir_sensor_key is required")
	}
	return nil
}
