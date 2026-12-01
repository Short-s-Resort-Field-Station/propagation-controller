package safety

import (
	"strings"
	"testing"
)

func TestDefaultConfigIsValid(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config rejected: %v", err)
	}
	// The pump backstop must sit above the 30-minute maximum soak.
	if cfg.MaxPumpRuntimeSeconds <= 30*60 {
		t.Errorf("max pump runtime %ds is not above the 30-minute soak", cfg.MaxPumpRuntimeSeconds)
	}
	if !cfg.ReservoirOfflineLockout {
		t.Error("the offline-reservoir lockout must default on")
	}
}

func TestConfigValidateRejectsEachBadField(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*Config)
		field string
	}{
		{"zero pump runtime", func(c *Config) { c.MaxPumpRuntimeSeconds = 0 }, "max_pump_runtime_seconds"},
		{"negative reservoir minimum", func(c *Config) { c.MinReservoirLevel = -1 }, "min_reservoir_level"},
		{"zero stale window", func(c *Config) { c.SensorStaleAfterSeconds = 0 }, "sensor_stale_after_seconds"},
		{"no reservoir sensor", func(c *Config) { c.ReservoirSensorKey = "" }, "reservoir_sensor_key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.edit(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Errorf("error %q does not name %s", err, tc.field)
			}
		})
	}
}

func TestConfigValidateAllowsZeroReservoirMinimum(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinReservoirLevel = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("a zero minimum is a legal way to turn the low-level rule off: %v", err)
	}
}
