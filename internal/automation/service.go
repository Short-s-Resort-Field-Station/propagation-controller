// Package automation runs the two automatic irrigation triggers (spec §9,
// §11, and the sensor-triggered irrigation addendum):
//
//   - Moisture rules: when a zone's soil sensor drops below its trigger
//     threshold, request a cycle — with hysteresis, minimum interval,
//     max-cycles-per-day, and sensor-offline lockout.
//   - Irrigation schedules: time-of-day rules from the schedules table.
//
// Both paths only ever Enqueue into the irrigation engine, so the one-zone-
// at-a-time rule holds no matter who asks for water. Missed schedules are
// skipped (spec §11.2 default): on startup evaluation begins at "now".
package automation

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/clock"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/storage"
)

type Service struct {
	engine    *irrigation.Engine
	zones     *storage.ZoneRepo
	cycles    *storage.CycleRepo
	rules     *storage.MoistureRuleRepo
	readings  *storage.ReadingRepo
	schedules *storage.ScheduleRepo
	settings  *storage.SettingsRepo
	events    *eventlog.Logger
	log       zerolog.Logger

	interval time.Duration
	nowFn    func() time.Time

	mu sync.Mutex
	// lastCheck bounds the schedule sweep: minute boundaries in
	// (lastCheck, now] fire. Initialized to Start time = missed runs skip.
	lastCheck time.Time
	// awaitingRecovery implements hysteresis: once a zone triggers, it stays
	// ineligible until the reading rises above recovered_above.
	awaitingRecovery map[string]bool
	// awaitingSince is when each waiting zone triggered, so the rule can
	// find the watering it asked for and see how it ended.
	awaitingSince map[string]time.Time
	// lastBlock de-duplicates "blocked" events per zone.
	lastBlock map[string]string
}

// Deps is what the automation service is built from. Interval 0 means 10 s.
type Deps struct {
	Engine    *irrigation.Engine
	Zones     *storage.ZoneRepo
	Cycles    *storage.CycleRepo
	Rules     *storage.MoistureRuleRepo
	Readings  *storage.ReadingRepo
	Schedules *storage.ScheduleRepo
	Settings  *storage.SettingsRepo
	Events    *eventlog.Logger
	Log       zerolog.Logger
	Interval  time.Duration
}

func NewService(d Deps) *Service {
	interval := d.Interval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	return &Service{
		engine: d.Engine, zones: d.Zones, cycles: d.Cycles, rules: d.Rules, readings: d.Readings,
		schedules: d.Schedules, settings: d.Settings, events: d.Events, log: d.Log,
		interval: interval, nowFn: time.Now,
		awaitingRecovery: map[string]bool{}, awaitingSince: map[string]time.Time{}, lastBlock: map[string]string{},
	}
}

// SetNowFunc injects a clock for tests.
func (s *Service) SetNowFunc(f func() time.Time) { s.nowFn = f }

func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	s.lastCheck = s.nowFn()
	s.mu.Unlock()
	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.Tick()
			}
		}
	}()
}

// Enabled reports the global automation switch (settings key "automation").
// Fail safe: a missing, unreadable, or malformed value means OFF — nothing
// waters because a PUT had a typo. The dashboard's
// automation toggle writes {"enabled": true} explicitly.
func (s *Service) Enabled() bool {
	raw, ok, err := s.settings.Get("automation")
	if err != nil || !ok {
		return false
	}
	v, _ := decodeSetting(raw)
	return v.Enabled
}

// MaintenanceActive reports the system maintenance switch (settings key
// "maintenance"). While it's on, all irrigation automation is suspended so
// pulling moisture probes or moving trays can't fire a pump; lighting is
// untouched (it's driven by the lighting service, not here) and manual
// watering still works through the API. Default off.
func (s *Service) MaintenanceActive() bool {
	raw, ok, err := s.settings.Get("maintenance")
	if err != nil || !ok {
		return false
	}
	return decodeMaintenance(raw).Active
}

// wateringWindow reads the optional morning window from the "automation"
// settings key: {"watering_window": {"start": "07:45", "end": "11:00"}}.
// Moisture-triggered soaks are only ENQUEUED inside [start, end) local time;
// a shelf that goes dry in the evening waits for the next morning, so
// watering happens once the lights are on. Schedules and manual runs are not gated. A missing or malformed
// window means no gate. Minutes since local midnight; end < start wraps.
func (s *Service) wateringWindow() (start, end int, ok bool) {
	raw, found, err := s.settings.Get("automation")
	if err != nil || !found {
		return 0, 0, false
	}
	v, readable := decodeSetting(raw)
	if !readable || v.WateringWindow == nil {
		return 0, 0, false
	}
	start, err1 := clock.ParseHHMM(v.WateringWindow.Start)
	end, err2 := clock.ParseHHMM(v.WateringWindow.End)
	if err1 != nil || err2 != nil || start == end {
		return 0, 0, false
	}
	return start, end, true
}

func inWindow(now time.Time, start, end int) bool {
	return clock.InWindow(clock.MinuteOfDay(now.Local()), start, end)
}

// enabledZones maps zone_key → enabled. A disabled shelf (e.g. its plant
// assignment was cleared) must never be watered by automation even if a stale
// moisture rule or schedule still points at it. On a lookup error every zone
// reads as disabled — fail-safe: skip watering rather than risk over-watering.
func (s *Service) enabledZones() map[string]bool {
	out := map[string]bool{}
	zones, err := s.zones.List()
	if err != nil {
		s.log.Error().Err(err).Msg("automation: cannot list zones; skipping this pass")
		return out
	}
	for _, z := range zones {
		out[z.ZoneKey] = z.Enabled
	}
	return out
}

// Tick runs one evaluation pass (exported for tests).
func (s *Service) Tick() {
	now := s.nowFn()
	s.mu.Lock()
	last := s.lastCheck
	s.lastCheck = now
	s.mu.Unlock()

	// Catch-up window is capped at two ticks. A bigger gap is a clock jump
	// (NTP sync after a cold boot with a lagging RTC) or a stall, and every
	// schedule minute inside it is a missed run, not a backlog to water
	// through now (§11.2).
	if limit := 2 * s.interval; now.Sub(last) > limit {
		s.events.Warn("schedule_catchup_skipped",
			fmt.Sprintf("clock advanced %s since the last check; schedules in that gap are skipped",
				now.Sub(last).Round(time.Second)),
			"system", map[string]any{"from": last.UTC(), "to": now.UTC()})
		last = now.Add(-limit)
	}

	if !s.Enabled() {
		return
	}
	// Maintenance mode suspends both automation paths (moisture + schedules).
	// Like a disabled switch, missed schedule slots simply skip (§11.2) — they
	// don't retroactively fire when maintenance ends, because lastCheck has
	// already advanced past them.
	if s.MaintenanceActive() {
		return
	}
	enabled := s.enabledZones()
	s.evaluateSchedules(last, now, enabled)
	s.evaluateMoistureRules(now, enabled)
}

// --- moisture-triggered irrigation ---

func (s *Service) evaluateMoistureRules(now time.Time, enabled map[string]bool) {
	rules, err := s.rules.ListEnabled()
	if err != nil {
		s.log.Error().Err(err).Msg("automation: cannot list moisture rules")
		return
	}
	for _, rule := range rules {
		s.evaluateMoistureRule(rule, now, enabled)
	}
}

func (s *Service) evaluateMoistureRule(rule storage.MoistureRule, now time.Time, enabled map[string]bool) {
	if !enabled[rule.ZoneKey] {
		return // shelf disabled — automation never waters it
	}
	latest, err := s.readings.Latest(rule.SensorKey)
	if err != nil {
		s.blockOnce(rule.ZoneKey, "reading_unreadable",
			fmt.Sprintf("zone %s moisture automation paused: the latest reading of %s could not be read: %v", rule.ZoneKey, rule.SensorKey, err))
		return
	}

	// Sensor offline behavior (spec addendum: "if sensor offline: do not
	// irrigate" when behavior is lockout).
	const staleAfter = 5 * time.Minute
	fresh := latest != nil && now.Sub(latest.ReadAt) <= staleAfter
	if !fresh {
		if rule.SensorOfflineBehavior == storage.OfflineLockout {
			s.blockOnce(rule.ZoneKey, "sensor_offline",
				fmt.Sprintf("zone %s moisture automation locked out: sensor %s has no recent reading",
					rule.ZoneKey, rule.SensorKey))
		}
		return
	}

	// A probe pulled out of its pot reads ~0 % — that is air, not a dry
	// shelf, and must never start a soak.
	if latest.Quality == storage.QualityOutOfMedia {
		s.blockOnce(rule.ZoneKey, "probe_out_of_media",
			fmt.Sprintf("zone %s moisture automation paused: probe %s is out of its pot", rule.ZoneKey, rule.SensorKey))
		return
	}

	// Hysteresis: after a trigger, wait for recovery above recovered_above
	// before the zone can trigger again.
	s.mu.Lock()
	awaiting := s.awaitingRecovery[rule.ZoneKey]
	s.mu.Unlock()
	if awaiting {
		recoverAt := rule.TriggerBelow
		if rule.RecoveredAbove != nil {
			recoverAt = *rule.RecoveredAbove
		}
		if latest.Value >= recoverAt {
			s.mu.Lock()
			s.awaitingRecovery[rule.ZoneKey] = false
			s.mu.Unlock()
			s.clearBlock(rule.ZoneKey)
			return
		}
		// Still dry. Waiting for a recovery that is not coming would leave the
		// shelf unwatered for good, so the wait ends when the watering it
		// asked for never ran, did not finish, or finished long ago.
		if !s.recoveryOverdue(rule, now) {
			return
		}
	}

	if latest.Value >= rule.TriggerBelow {
		s.clearBlock(rule.ZoneKey)
		return
	}

	// Below threshold — hold for the morning watering window if one is set.
	if start, end, ok := s.wateringWindow(); ok && !inWindow(now, start, end) {
		s.blockOnce(rule.ZoneKey, "outside_window",
			fmt.Sprintf("zone %s below moisture threshold; waiting for the watering window %02d:%02d–%02d:%02d",
				rule.ZoneKey, start/60, start%60, end/60, end%60))
		return
	}

	// Below threshold — check the rule's own guards. (Reservoir level,
	// e-stop, and pump lockouts are enforced by the safety supervisor and
	// the engine's precheck; they don't need re-implementing here.)
	if rule.MinimumIntervalMinutes > 0 {
		lastCycle, err := s.cycles.LastAttemptForZone(rule.ZoneID)
		if err != nil {
			// Fail safe, as enabledZones does: a guard that cannot be
			// checked holds the soak rather than risk watering twice.
			s.blockOnce(rule.ZoneKey, "guard_unreadable",
				fmt.Sprintf("zone %s below moisture threshold but its last cycle could not be read; holding: %v", rule.ZoneKey, err))
			return
		}
		if lastCycle != nil {
			nextAllowed := lastCycle.StartedAt.Add(time.Duration(rule.MinimumIntervalMinutes) * time.Minute)
			if now.Before(nextAllowed) {
				s.blockOnce(rule.ZoneKey, "min_interval",
					fmt.Sprintf("zone %s below moisture threshold but minimum interval not elapsed (next allowed %s)",
						rule.ZoneKey, nextAllowed.Format(time.RFC3339)))
				return
			}
		}
	}
	if rule.MaxCyclesPerDay != nil {
		// Rolling 24h window; counts only moisture-triggered cycles —
		// manual runs are the grower's business.
		n, err := s.cycles.CountCyclesSince(rule.ZoneID, storage.TriggerMoisture, now.Add(-24*time.Hour))
		if err != nil {
			s.blockOnce(rule.ZoneKey, "guard_unreadable",
				fmt.Sprintf("zone %s below moisture threshold but its cycle count could not be read; holding: %v", rule.ZoneKey, err))
			return
		}
		if n >= *rule.MaxCyclesPerDay {
			s.blockOnce(rule.ZoneKey, "max_cycles",
				fmt.Sprintf("zone %s below moisture threshold but at its daily limit (%d cycles/24h)",
					rule.ZoneKey, *rule.MaxCyclesPerDay))
			return
		}
	}

	pos, err := s.engine.Enqueue(irrigation.Request{
		ZoneKey:         rule.ZoneKey,
		DurationSeconds: rule.RunDurationSeconds,
		TriggerType:     storage.TriggerMoisture,
		TriggerSource:   rule.SensorKey,
		Reason:          fmt.Sprintf("moisture %.1f below threshold %.1f", latest.Value, rule.TriggerBelow),
	})
	if err != nil {
		// Already queued/running, safety lockout, etc. — logged once.
		s.blockOnce(rule.ZoneKey, "enqueue:"+err.Error(),
			fmt.Sprintf("zone %s moisture trigger blocked: %s", rule.ZoneKey, err.Error()))
		return
	}
	s.mu.Lock()
	s.awaitingRecovery[rule.ZoneKey] = true
	s.awaitingSince[rule.ZoneKey] = now
	s.mu.Unlock()
	s.clearBlock(rule.ZoneKey)
	s.events.Info(eventlog.EventMoistureTrigger,
		fmt.Sprintf("zone %s moisture %.1f fell below %.1f; irrigation queued (%ds, position %d)",
			rule.ZoneKey, latest.Value, rule.TriggerBelow, rule.RunDurationSeconds, pos),
		"system", map[string]any{
			eventlog.DetailZone: rule.ZoneKey, "sensor": rule.SensorKey, "value": latest.Value,
			"threshold": rule.TriggerBelow, "duration_seconds": rule.RunDurationSeconds,
		})
}

// How long a shelf that is still dry waits before the moisture rule may try
// again: after a watering that never ran or did not finish, and after one
// that finished but did not bring the reading back up.
const (
	retryAfterUnfinished   = 10 * time.Minute
	retryAfterNotRecovered = 6 * time.Hour
)

// recoveryOverdue ends a zone's wait-for-recovery when that recovery cannot
// be expected any more, and reports whether it did. The watering the rule
// queued may have been refused, aborted (reservoir low, a stop, a fault) or
// dropped from the queue: then no water arrived and the shelf must be tried
// again. Or it completed and the probe still reads dry hours later: then the
// rule may water again, within its own interval and daily limits. Each case
// is logged, so a shelf that keeps needing this is visible.
func (s *Service) recoveryOverdue(rule storage.MoistureRule, now time.Time) bool {
	if s.engine.ZoneState(rule.ZoneKey) != "ready" {
		return false // queued or running: wait for it
	}
	s.mu.Lock()
	since := s.awaitingSince[rule.ZoneKey]
	s.mu.Unlock()
	last, err := s.cycles.LastByTriggerForZone(rule.ZoneID, storage.TriggerMoisture)
	if err != nil {
		return false
	}
	var why string
	switch {
	case last == nil || last.StartedAt.Before(since.Add(-time.Minute)):
		if now.Sub(since) < retryAfterUnfinished {
			return false
		}
		why = "the watering it queued never ran"
	case last.EndedAt == nil:
		return false
	case last.Result != storage.CycleComplete:
		if now.Sub(*last.EndedAt) < retryAfterUnfinished {
			return false
		}
		why = "its last watering ended " + last.Result
	default:
		if now.Sub(*last.EndedAt) < retryAfterNotRecovered {
			return false
		}
		why = fmt.Sprintf("the reading has not recovered %s after a completed watering", retryAfterNotRecovered)
	}
	s.mu.Lock()
	s.awaitingRecovery[rule.ZoneKey] = false
	s.mu.Unlock()
	s.events.Warn("moisture_retry",
		fmt.Sprintf("zone %s is still below its moisture threshold and %s; the moisture rule may water it again", rule.ZoneKey, why),
		"system", map[string]any{eventlog.DetailZone: rule.ZoneKey, "sensor": rule.SensorKey})
	return true
}

// blockOnce emits a warning event only when the block reason changes, so a
// persistent condition doesn't spam the event log every tick.
func (s *Service) blockOnce(zoneKey, reason, message string) {
	s.mu.Lock()
	changed := s.lastBlock[zoneKey] != reason
	s.lastBlock[zoneKey] = reason
	s.mu.Unlock()
	if changed {
		s.events.Warn(eventlog.EventMoistureBlocked, message, "system", map[string]any{eventlog.DetailZone: zoneKey})
	}
}

func (s *Service) clearBlock(zoneKey string) {
	s.mu.Lock()
	delete(s.lastBlock, zoneKey)
	s.mu.Unlock()
}
