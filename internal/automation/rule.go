package automation

import (
	"fmt"

	"propagation-controller/internal/storage"
)

// ValidateRule checks a moisture rule for a shelf whose floods are capped at
// maxFloodSeconds, and fills the default offline behaviour (lockout). The
// error is written for the person editing the rule.
func ValidateRule(r *storage.MoistureRule, maxFloodSeconds int) error {
	switch {
	case r.SensorKey == "":
		return fmt.Errorf("sensor_key is required")
	case r.TriggerBelow <= 0 || r.TriggerBelow >= 100:
		return fmt.Errorf("trigger_below must be between 0 and 100")
	case r.RecoveredAbove != nil && *r.RecoveredAbove <= r.TriggerBelow:
		return fmt.Errorf("recovered_above must be greater than trigger_below")
	case r.RunDurationSeconds <= 0 || r.RunDurationSeconds > maxFloodSeconds:
		return fmt.Errorf("run_duration_seconds must be > 0 and within the zone's max flood duration")
	case r.MinimumIntervalMinutes < 0:
		return fmt.Errorf("minimum_interval_minutes must be >= 0")
	case r.MaxCyclesPerDay != nil && *r.MaxCyclesPerDay < 1:
		return fmt.Errorf("max_cycles_per_day must be >= 1")
	}
	switch r.SensorOfflineBehavior {
	case "":
		r.SensorOfflineBehavior = storage.OfflineLockout
	case storage.OfflineLockout, storage.OfflineIgnore:
	default:
		return fmt.Errorf(`sensor_offline_behavior must be "%s" or "%s"`, storage.OfflineLockout, storage.OfflineIgnore)
	}
	return nil
}
