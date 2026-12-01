package automation

import (
	"testing"

	"propagation-controller/internal/storage"
)

func TestValidateRule(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	i := func(n int) *int { return &n }
	good := func() storage.MoistureRule {
		return storage.MoistureRule{SensorKey: "soil_zone_1_moisture", TriggerBelow: 25, RecoveredAbove: f(40),
			RunDurationSeconds: 1020, MinimumIntervalMinutes: 240, MaxCyclesPerDay: i(2)}
	}
	r := good()
	if err := ValidateRule(&r, 1800); err != nil || r.SensorOfflineBehavior != storage.OfflineLockout {
		t.Fatalf("good rule: %v, offline %q", err, r.SensorOfflineBehavior)
	}
	for name, mutate := range map[string]func(*storage.MoistureRule){
		"no sensor":        func(r *storage.MoistureRule) { r.SensorKey = "" },
		"trigger 0":        func(r *storage.MoistureRule) { r.TriggerBelow = 0 },
		"trigger 100":      func(r *storage.MoistureRule) { r.TriggerBelow = 100 },
		"recover below":    func(r *storage.MoistureRule) { r.RecoveredAbove = f(20) },
		"soak too long":    func(r *storage.MoistureRule) { r.RunDurationSeconds = 1801 },
		"no soak":          func(r *storage.MoistureRule) { r.RunDurationSeconds = 0 },
		"negative gap":     func(r *storage.MoistureRule) { r.MinimumIntervalMinutes = -1 },
		"zero cycles":      func(r *storage.MoistureRule) { r.MaxCyclesPerDay = i(0) },
		"unknown behavior": func(r *storage.MoistureRule) { r.SensorOfflineBehavior = "panic" },
	} {
		r := good()
		mutate(&r)
		if err := ValidateRule(&r, 1800); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
	r = good()
	r.SensorOfflineBehavior = storage.OfflineIgnore
	if err := ValidateRule(&r, 1800); err != nil || r.SensorOfflineBehavior != storage.OfflineIgnore {
		t.Errorf("ignore is allowed: %v", err)
	}
}
