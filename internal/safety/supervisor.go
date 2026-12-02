// Package safety implements the safety supervisor (spec §12). It runs a
// continuous enforcement loop inside propagationd and gates every relay-on
// command. Safety before convenience: rules here override every other actor.
package safety

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// Lockout keys.
const (
	LockoutReservoirLow     = "reservoir_low"
	LockoutReservoirOffline = "reservoir_sensor_offline"
	LockoutPumpMaxRuntime   = "pump_max_runtime"
	LockoutPumpNoFlow       = "pump_no_flow"
)

// stateKey is the settings row holding the latched state that must survive
// a restart: the e-stop and manual lockouts. Auto
// lockouts are not stored; they re-evaluate from live readings.
const stateKey = "safety_state"

// dbErrorThreshold is how many consecutive failed reservoir reads count as
// a persistent DB fault rather than a blip.
const dbErrorThreshold = 3

type persistedState struct {
	EmergencyStop EstopState `json:"emergency_stop"`
	Lockouts      []Lockout  `json:"lockouts"`
}

type Lockout struct {
	Key    string    `json:"key"`
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
	// Auto lockouts track a live condition and clear themselves when it
	// resolves; manual lockouts require an admin clear.
	Auto bool `json:"auto"`
}

type EstopState struct {
	Active bool      `json:"active"`
	Reason string    `json:"reason,omitempty"`
	Actor  string    `json:"actor,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

type Status struct {
	EmergencyStop EstopState `json:"emergency_stop"`
	Lockouts      []Lockout  `json:"lockouts"`
	Pump          PumpStatus `json:"pump"`
	Reservoir     ResStatus  `json:"reservoir"`
	Config        Config     `json:"config"`
}

type PumpStatus struct {
	Running           bool `json:"running"`
	OnForSeconds      int  `json:"on_for_seconds"`
	MaxRuntimeSeconds int  `json:"max_runtime_seconds"`
}

type ResStatus struct {
	Level        *float64   `json:"level"`
	ReadAt       *time.Time `json:"read_at,omitempty"`
	MinLevel     float64    `json:"min_level"`
	SensorHealth string     `json:"sensor_health"` // ok | stale | no_data
}

type Supervisor struct {
	mgr      *devices.Manager
	readings *storage.ReadingRepo
	settings *storage.SettingsRepo
	events   *eventlog.Logger
	log      zerolog.Logger
	interval time.Duration

	mu          sync.Mutex
	cfg         Config
	estop       EstopState
	lockouts    map[string]*Lockout
	pumpOnSince *time.Time
	running     bool
	// pumpExpected is the irrigation engine's word that it is running the
	// pump right now. Used to decide whether a pump found on after a relay
	// outage is a cycle or an orphan.
	pumpExpected bool
	relayDown    bool
	dbErrors     int
	onEstop      func(context.Context)
	onReset      []func()
}

// Deps is what a Supervisor watches and acts through. Interval <= 0 means
// one second.
type Deps struct {
	Manager  *devices.Manager
	Readings *storage.ReadingRepo
	Settings *storage.SettingsRepo
	Events   *eventlog.Logger
	Log      zerolog.Logger
	Interval time.Duration
}

func NewSupervisor(d Deps) *Supervisor {
	interval := d.Interval
	if interval <= 0 {
		interval = time.Second
	}
	return &Supervisor{
		mgr:      d.Manager,
		readings: d.Readings,
		settings: d.Settings,
		events:   d.Events,
		log:      d.Log,
		interval: interval,
		cfg:      DefaultConfig(),
		lockouts: map[string]*Lockout{},
	}
}

// Start loads persisted config and launches the enforcement loop.
func (s *Supervisor) Start(ctx context.Context) error {
	raw, ok, err := s.settings.Get("safety")
	if err != nil {
		return err
	}
	if ok {
		var cfg Config
		if err := json.Unmarshal([]byte(raw), &cfg); err == nil && cfg.Validate() == nil {
			s.mu.Lock()
			s.cfg = cfg
			s.mu.Unlock()
		} else {
			s.events.Warn("safety_config_invalid", "stored safety config is invalid; using defaults", "startup", nil)
		}
	} else {
		body, _ := json.Marshal(DefaultConfig())
		s.settings.Set("safety", string(body))
	}

	// Latched state comes back before the loop runs: an e-stop that was
	// never reset must still be an e-stop after a deploy or a power blip.
	s.loadState(ctx)

	s.mu.Lock()
	s.running = true
	s.mu.Unlock()

	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				s.mu.Lock()
				s.running = false
				s.mu.Unlock()
				return
			case <-ticker.C:
				s.tick(ctx)
			}
		}
	}()
	s.events.Info("safety_supervisor_started", "safety supervisor running", "startup", nil)
	return nil
}

// UpdateConfig applies and persists new limits at runtime.
func (s *Supervisor) UpdateConfig(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := s.settings.Set("safety", string(body)); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	s.events.Info("safety_config_updated", "safety limits updated", "api", map[string]any{"config": cfg})
	return nil
}

// Config returns the limits in force.
func (s *Supervisor) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// OnReset registers a hook run after an emergency stop is reset. The lights
// and fans use it to go back to what their schedule or override says: the
// stop switched them off behind their backs, and they only act on changes.
func (s *Supervisor) OnReset(fn func()) {
	s.mu.Lock()
	s.onReset = append(s.onReset, fn)
	s.mu.Unlock()
}

// OnEmergencyStop registers a hook run on every e-stop, before the relays
// are forced: the irrigation engine uses it to abort the active cycle and
// clear the queue so it does not sit "draining" against a closed valve.
// It gets the e-stop's context, which carries the person who pressed it, if
// anyone did.
func (s *Supervisor) OnEmergencyStop(fn func(context.Context)) {
	s.mu.Lock()
	s.onEstop = fn
	s.mu.Unlock()
}

// SetPumpExpected is the engine's report that it is (true) or is no longer
// (false) running the pump. On false, if the relay confirms off, the runtime
// window closes immediately instead of at the next 1 Hz sample — otherwise
// back-to-back soaks with drain_seconds=0 read as one long run and trip the
// backstop.
func (s *Supervisor) SetPumpExpected(on bool) {
	s.mu.Lock()
	s.pumpExpected = on
	s.mu.Unlock()
	if on {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if info, err := s.mgr.GetRelay(ctx, devices.PumpChannel); err == nil && info.State == relay.Off {
		s.mu.Lock()
		s.pumpOnSince = nil
		s.mu.Unlock()
	}
}

// ReportPumpNoFlow latches the pump out after the irrigation engine ran it
// and the reservoir level never moved. Manual clear, like the max-runtime lockout: a pump
// that moves no water gets looked at before automation runs it dry again.
func (s *Supervisor) ReportPumpNoFlow(reason string) {
	s.setLockout(LockoutPumpNoFlow, reason, false)
}

// Authorize is consulted before any relay command is executed. Turning
// things OFF is always allowed — safety must never trap a relay on.
func (s *Supervisor) Authorize(channel int, state relay.State) error {
	if state == relay.Off {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.estop.Active {
		return fmt.Errorf("emergency stop is active (reason: %s) — reset required before any relay can be turned on", s.estop.Reason)
	}
	if channel == devices.PumpChannel && len(s.lockouts) > 0 {
		keys := make([]string, 0, len(s.lockouts))
		for k := range s.lockouts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return fmt.Errorf("pump is locked out: %s", strings.Join(keys, ", "))
	}
	return nil
}

// EmergencyStop forces the safe state and latches until Reset (spec §12.3).
// actor is the screen label; the person who pressed it, if any, comes from
// ctx (devices.WithRequester) and goes on the relay actions and the event.
func (s *Supervisor) EmergencyStop(ctx context.Context, actor, reason string) {
	if reason == "" {
		reason = "emergency stop"
	}
	s.mu.Lock()
	alreadyActive := s.estop.Active
	s.estop = EstopState{Active: true, Reason: reason, Actor: actor, At: time.Now().UTC()}
	includeLights := s.cfg.EstopIncludesLights
	hook := s.onEstop
	s.persistStateLocked()
	s.mu.Unlock()

	if hook != nil {
		hook(ctx)
	}
	s.forceSafeState(ctx, includeLights, "emergency stop")
	if !alreadyActive {
		s.events.Error("emergency_stop", "EMERGENCY STOP activated — manual reset required", actor,
			eventlog.WithUser(map[string]any{"reason": reason}, devices.RequesterFrom(ctx)))
	}
}

// Reset clears everything that is latched and waiting on a person: the
// emergency stop and any manual lockout (e.g. pump_max_runtime). Auto
// lockouts are untouched; they track a live condition and clear themselves.
// One reset, from either screen, clears the e-stop and the latched lockouts
// together, so no latch needs a separate command to clear. The person who
// asked, if any, comes from ctx.
func (s *Supervisor) Reset(ctx context.Context, actor string) error {
	person := devices.RequesterFrom(ctx)
	wasStopped, hooks, err := s.resetLocked(actor, person)
	if err == nil && wasStopped {
		for _, fn := range hooks {
			fn()
		}
	}
	return err
}

func (s *Supervisor) resetLocked(actor, person string) (wasStopped bool, hooks []func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var latched []string
	for key, lo := range s.lockouts {
		if !lo.Auto {
			latched = append(latched, key)
		}
	}
	if !s.estop.Active && len(latched) == 0 {
		return false, nil, fmt.Errorf("nothing to reset: no emergency stop and no latched lockout")
	}
	wasStopped, hooks = s.estop.Active, s.onReset
	if s.estop.Active {
		s.estop = EstopState{}
		s.events.Info("emergency_stop_reset", "emergency stop reset; automation may resume", actor,
			eventlog.WithUser(nil, person))
	}
	for _, key := range latched {
		delete(s.lockouts, key)
		s.events.Info(eventlog.EventSafetyLockoutClear, fmt.Sprintf("lockout %s cleared", key), actor,
			eventlog.WithUser(map[string]any{eventlog.DetailLockout: key}, person))
	}
	s.persistStateLocked()
	return wasStopped, hooks, nil
}

// ClearLockout clears one manual lockout. The person who asked, if any,
// comes from ctx.
func (s *Supervisor) ClearLockout(ctx context.Context, key, actor string) error {
	person := devices.RequesterFrom(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	lo, ok := s.lockouts[key]
	if !ok {
		return fmt.Errorf("no active lockout %q", key)
	}
	if lo.Auto {
		return fmt.Errorf("lockout %q tracks a live condition and clears itself when the condition resolves", key)
	}
	delete(s.lockouts, key)
	s.persistStateLocked()
	s.events.Info(eventlog.EventSafetyLockoutClear, fmt.Sprintf("lockout %s cleared", key), actor,
		eventlog.WithUser(map[string]any{eventlog.DetailLockout: key}, person))
	return nil
}

func (s *Supervisor) Status(ctx context.Context) Status {
	s.mu.Lock()
	cfg := s.cfg
	estop := s.estop
	lockouts := make([]Lockout, 0, len(s.lockouts))
	for _, lo := range s.lockouts {
		lockouts = append(lockouts, *lo)
	}
	pumpSince := s.pumpOnSince
	s.mu.Unlock()

	sort.Slice(lockouts, func(i, j int) bool { return lockouts[i].Key < lockouts[j].Key })

	st := Status{
		EmergencyStop: estop,
		Lockouts:      lockouts,
		Pump:          PumpStatus{MaxRuntimeSeconds: cfg.MaxPumpRuntimeSeconds},
		Reservoir:     ResStatus{MinLevel: cfg.MinReservoirLevel, SensorHealth: "no_data"},
		Config:        cfg,
	}
	if pumpSince != nil {
		st.Pump.Running = true
		st.Pump.OnForSeconds = int(time.Since(*pumpSince).Seconds())
	}
	if latest, err := s.readings.Latest(cfg.ReservoirSensorKey); err == nil && latest != nil {
		st.Reservoir.Level = &latest.Value
		st.Reservoir.ReadAt = &latest.ReadAt
		if time.Since(latest.ReadAt) > time.Duration(cfg.SensorStaleAfterSeconds)*time.Second {
			st.Reservoir.SensorHealth = "stale"
		} else {
			st.Reservoir.SensorHealth = "ok"
		}
	}
	return st
}

// HealthStatus reports the supervisor state for the health endpoint.
func (s *Supervisor) HealthStatus() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.running:
		return "not_running"
	case s.estop.Active:
		return "emergency_stop"
	default:
		return "running"
	}
}
