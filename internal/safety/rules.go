package safety

import (
	"context"
	"fmt"
	"time"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
)

// tick is one pass of the enforcement loop.
func (s *Supervisor) tick(ctx context.Context) {
	s.mu.Lock()
	cfg := s.cfg
	estopActive := s.estop.Active
	includeLights := s.cfg.EstopIncludesLights
	s.mu.Unlock()

	// While e-stop is latched, keep re-forcing the safe state so nothing can
	// sneak a relay on between ticks.
	if estopActive {
		s.forceSafeState(ctx, includeLights, "emergency stop enforcement")
		return
	}

	snapshot, err := s.mgr.Snapshot(ctx)
	if err != nil {
		// Relay controller unreachable: nothing to enforce against. Say so
		// once per outage; the relays hold their last state on external
		// 12 V, so an operator needs to know.
		s.mu.Lock()
		first := !s.relayDown
		s.relayDown = true
		s.mu.Unlock()
		if first {
			s.events.Error("relay_controller_unreachable",
				"relay controller unreachable — relays hold their last state; pump cannot be switched off until it returns",
				"safety_supervisor", map[string]any{"error": err.Error()})
		}
		return
	}
	pumpOn := false
	for _, r := range snapshot {
		if r.Channel == devices.PumpChannel {
			pumpOn = r.State == relay.On
		}
	}

	s.mu.Lock()
	recovered := s.relayDown
	s.relayDown = false
	expected := s.pumpExpected
	s.mu.Unlock()
	if recovered && pumpOn && !expected {
		// The board came back with the pump on and no cycle claiming it:
		// whatever started it may have died during the outage.
		if _, err := s.mgr.SetRelay(ctx, devices.PumpChannel, relay.Off, "safety_supervisor",
			"relay controller recovered with pump on and no cycle running", 0); err == nil {
			s.events.Warn("pump_forced_off",
				"pump forced off after relay controller recovery — no irrigation cycle was running",
				"safety_supervisor", nil)
			pumpOn = false
		}
	}

	s.trackPumpRuntime(ctx, pumpOn, cfg)
	s.evaluateReservoir(ctx, cfg)

	// If any pump lockout is active while the pump is running, stop it.
	s.mu.Lock()
	lockedOut := len(s.lockouts) > 0
	s.mu.Unlock()
	if lockedOut && pumpOn {
		if _, err := s.mgr.SetRelay(ctx, devices.PumpChannel, relay.Off, "safety_supervisor", "pump lockout active", 0); err == nil {
			s.events.Warn("pump_forced_off", "pump forced off by active lockout", "safety_supervisor", nil)
		}
	}
}

func (s *Supervisor) trackPumpRuntime(ctx context.Context, pumpOn bool, cfg Config) {
	s.mu.Lock()
	if !pumpOn {
		s.pumpOnSince = nil
		s.mu.Unlock()
		return
	}
	if s.pumpOnSince == nil {
		now := time.Now()
		s.pumpOnSince = &now
		s.mu.Unlock()
		return
	}
	runtime := time.Since(*s.pumpOnSince)
	s.mu.Unlock()

	if runtime <= time.Duration(cfg.MaxPumpRuntimeSeconds)*time.Second {
		return
	}
	// Rule 1: pump exceeded max runtime. Force off and latch a manual-clear
	// lockout — something upstream failed to stop it, so a human looks first.
	if _, err := s.mgr.SetRelay(ctx, devices.PumpChannel, relay.Off, "safety_supervisor",
		fmt.Sprintf("max pump runtime %ds exceeded", cfg.MaxPumpRuntimeSeconds), 0); err != nil {
		s.events.Error("pump_stop_failed",
			"pump exceeded max runtime AND the off command failed — check hardware immediately",
			"safety_supervisor", map[string]any{"error": err.Error()})
	}
	s.setLockout(LockoutPumpMaxRuntime,
		fmt.Sprintf("pump ran longer than the configured maximum of %ds", cfg.MaxPumpRuntimeSeconds), false)
	s.mu.Lock()
	s.pumpOnSince = nil
	s.mu.Unlock()
}

func (s *Supervisor) evaluateReservoir(ctx context.Context, cfg Config) {
	latest, err := s.readings.Latest(cfg.ReservoirSensorKey)
	if err != nil {
		// A DB that cannot be read means the level cannot be verified; after
		// a few consecutive failures treat it like a dead sensor rather than
		// freezing the last lockout state.
		s.mu.Lock()
		s.dbErrors++
		n := s.dbErrors
		s.mu.Unlock()
		if n == dbErrorThreshold {
			s.events.Error("safety_db_read_failed",
				"reservoir reading unavailable: database reads failing; irrigation locked out",
				"safety_supervisor", map[string]any{"error": err.Error()})
			s.setLockout(LockoutReservoirOffline,
				"reservoir level cannot be verified: database reads failing", true)
		}
		return
	}
	s.mu.Lock()
	s.dbErrors = 0
	s.mu.Unlock()

	fresh := latest != nil &&
		time.Since(latest.ReadAt) <= time.Duration(cfg.SensorStaleAfterSeconds)*time.Second

	// Rule 4: reservoir sensor offline/stale locks out irrigation, unless
	// the operator explicitly disabled that behavior.
	if cfg.ReservoirOfflineLockout {
		if !fresh {
			s.setLockout(LockoutReservoirOffline,
				"reservoir sensor has no recent reading; irrigation locked out", true)
		} else {
			s.clearAutoLockout(LockoutReservoirOffline)
		}
	} else {
		s.clearAutoLockout(LockoutReservoirOffline)
	}

	// Rule 3: level below minimum locks the pump out. Auto-clears once the
	// level recovers above the minimum.
	if fresh {
		if latest.Value < cfg.MinReservoirLevel {
			s.setLockout(LockoutReservoirLow,
				fmt.Sprintf("reservoir level %.1f below minimum %.1f", latest.Value, cfg.MinReservoirLevel), true)
		} else {
			s.clearAutoLockout(LockoutReservoirLow)
		}
	}
}

func (s *Supervisor) forceSafeState(ctx context.Context, includeLights bool, reason string) {
	states, err := s.mgr.Snapshot(ctx)
	if err != nil {
		// The relay states could not be read: switch every safe-off channel
		// off blind (off is always allowed and harmless if already off)
		// rather than doing nothing, and say so.
		s.events.Error("safe_state_unverified",
			"could not read the relays; forcing the safe-off channels off without checking: "+err.Error(),
			"safety_supervisor", map[string]any{"reason": reason})
		for _, ch := range devices.SafeOffChannels() {
			s.mgr.SetRelay(ctx, ch, relay.Off, "safety_supervisor", reason, 0)
		}
		if includeLights {
			s.mgr.SetRelay(ctx, devices.LightsChannel, relay.Off, "safety_supervisor", reason, 0)
		}
		return
	}
	for _, r := range states {
		if r.Channel == devices.LightsChannel && !includeLights {
			continue
		}
		if r.State == relay.On {
			s.mgr.SetRelay(ctx, r.Channel, relay.Off, "safety_supervisor", reason, 0)
		}
	}
}

func (s *Supervisor) setLockout(key, reason string, auto bool) {
	s.mu.Lock()
	_, exists := s.lockouts[key]
	if !exists {
		s.lockouts[key] = &Lockout{Key: key, Reason: reason, Since: time.Now().UTC(), Auto: auto}
		if !auto {
			s.persistStateLocked()
		}
	}
	s.mu.Unlock()
	if !exists {
		s.events.Warn(eventlog.EventSafetyLockout, reason, "safety_supervisor", map[string]any{eventlog.DetailLockout: key})
	}
}

func (s *Supervisor) clearAutoLockout(key string) {
	s.mu.Lock()
	lo, exists := s.lockouts[key]
	if exists && lo.Auto {
		delete(s.lockouts, key)
	} else {
		exists = false
	}
	s.mu.Unlock()
	if exists {
		s.events.Info(eventlog.EventSafetyLockoutClear, fmt.Sprintf("lockout %s cleared (condition resolved)", key),
			"safety_supervisor", map[string]any{eventlog.DetailLockout: key})
	}
}
