package safety

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
)

// loadState restores the e-stop latch and manual lockouts from settings and
// re-forces the safe state if the latch is set.
func (s *Supervisor) loadState(ctx context.Context) {
	raw, ok, err := s.settings.Get(stateKey)
	if err != nil {
		s.events.Error("safety_state_load_failed", "could not read persisted safety state", "startup",
			map[string]any{"error": err.Error()})
		return
	}
	if !ok {
		return
	}
	var st persistedState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		s.events.Error("safety_state_invalid", "persisted safety state is unreadable; ignoring", "startup",
			map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	s.estop = st.EmergencyStop
	restored := make([]string, 0, len(st.Lockouts))
	for _, lo := range st.Lockouts {
		if lo.Auto || lo.Key == "" {
			continue
		}
		l := lo
		s.lockouts[lo.Key] = &l
		restored = append(restored, lo.Key)
	}
	estop := s.estop
	includeLights := s.cfg.EstopIncludesLights
	s.mu.Unlock()

	if estop.Active {
		s.forceSafeState(ctx, includeLights, "emergency stop restored after restart")
		s.events.Error("emergency_stop_restored",
			"EMERGENCY STOP still latched from before the restart — manual reset required", "startup",
			map[string]any{"reason": estop.Reason, "actor": estop.Actor, "at": estop.At})
	}
	if len(restored) > 0 {
		sort.Strings(restored)
		s.events.Warn("safety_lockouts_restored",
			"manual lockouts restored after restart: "+strings.Join(restored, ", "), "startup",
			map[string]any{"lockouts": restored})
	}
}

// persistStateLocked writes the e-stop latch and manual lockouts. Caller
// must hold s.mu.
func (s *Supervisor) persistStateLocked() {
	st := persistedState{EmergencyStop: s.estop, Lockouts: []Lockout{}}
	for _, lo := range s.lockouts {
		if !lo.Auto {
			st.Lockouts = append(st.Lockouts, *lo)
		}
	}
	sort.Slice(st.Lockouts, func(i, j int) bool { return st.Lockouts[i].Key < st.Lockouts[j].Key })
	body, err := json.Marshal(st)
	if err == nil {
		err = s.settings.Set(stateKey, string(body))
	}
	if err != nil {
		s.log.Error().Err(err).Msg("safety: failed to persist state")
	}
}
