// Package lighting implements rack lighting control (spec §10): one relay
// for the whole rack (all-or-nothing — per-shelf cuts
// happen at the physical switch), a daily photoperiod schedule, manual
// overrides with optional expiry, and restore-expected-state after reboot.
//
// The control loop is edge-triggered: it applies the scheduled state at
// startup and at schedule transitions, but otherwise leaves the relay alone,
// so a raw relay command from diagnostics isn't silently fought.
//
// The same scheduler drives the circulation fans (NewFanService, on the fan
// relay): it is a generic timed-relay photoperiod scheduler, named for its
// first and main use. What differs between the two is one Instance value.
package lighting

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/clock"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/fault"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

const scheduleKey = "lighting"

// overrideKey is the settings row that carries a manual override across a
// restart: with the schedule disabled and the lights on by hand, a power
// blip must not leave the rack dark until a human notices. Cleared overrides are stored as JSON null.
const overrideKey = "lighting_override"

// FanScheduleKey / FanOverrideKey are the fan instance's rows (see NewFanService).
const (
	FanScheduleKey = "fans"
	FanOverrideKey = "fans_override"
)

// Rule is the schedules-table rule_json payload.
type Rule struct {
	OnTime  string   `json:"on_time"`        // "06:00"
	OffTime string   `json:"off_time"`       // "19:30"
	Days    []string `json:"days,omitempty"` // lowercase mon..sun; empty = daily
}

type Schedule struct {
	Enabled  bool   `json:"enabled"`
	Timezone string `json:"timezone"`
	Rule
}

func (s Schedule) Validate() error {
	if _, err := clock.ParseHHMM(s.OnTime); err != nil {
		return fmt.Errorf("on_time: %w", err)
	}
	if _, err := clock.ParseHHMM(s.OffTime); err != nil {
		return fmt.Errorf("off_time: %w", err)
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return fmt.Errorf("unknown timezone %q", s.Timezone)
	}
	return clock.ValidateDays(s.Days)
}

// Mode is a manual override request: force the relay on or off, or hand it
// back to the schedule.
type Mode string

const (
	ModeOn   Mode = "on"
	ModeOff  Mode = "off"
	ModeAuto Mode = "auto" // clears the override; only a request, never stored
)

type Override struct {
	Mode  Mode       `json:"mode"` // ModeOn | ModeOff
	Until *time.Time `json:"until,omitempty"`
	Actor string     `json:"actor"`
	Since time.Time  `json:"since"`
}

// Instance is what one scheduler drives and where it keeps its rows. The
// lighting and fan services differ only in this; the loop and the override
// semantics are the same.
type Instance struct {
	Channel      int    // relay channel
	Label        string // event-type prefix, log tag and relay-action text: "lighting" | "fans"
	ScheduleKey  string // schedules-table key
	ScheduleName string
	ScheduleType string
	OverrideKey  string // settings row that carries a manual override across restarts
	Default      Rule   // seeded by EnsureDefault when no schedule row exists
}

// lightsInstance: one relay for the whole rack, 06:00–19:30 daily
// (design handoff).
var lightsInstance = Instance{
	Channel: devices.LightsChannel, Label: "lighting",
	ScheduleKey: scheduleKey, ScheduleName: "Rack lighting photoperiod", ScheduleType: "lighting",
	OverrideKey: overrideKey,
	Default:     Rule{OnTime: "06:00", OffTime: "19:30"},
}

// fansInstance: the circulation fans, one 90-minute run every afternoon,
// 13:30–15:00, while the lights are on.
var fansInstance = Instance{
	Channel: devices.FansChannel, Label: "fans",
	ScheduleKey: FanScheduleKey, ScheduleName: "Circulation fan schedule", ScheduleType: "fans",
	OverrideKey: FanOverrideKey,
	Default:     Rule{OnTime: "13:30", OffTime: "15:00"},
}

// Deps are the shared dependencies every scheduler instance needs.
type Deps struct {
	Manager   *devices.Manager
	Safety    *safety.Supervisor
	Schedules *storage.ScheduleRepo
	Settings  *storage.SettingsRepo
	Events    *eventlog.Logger
	Log       zerolog.Logger
	Interval  time.Duration // tick period; <= 0 means 15 s
}

type Service struct {
	inst Instance

	mgr       *devices.Manager
	safety    *safety.Supervisor
	schedules *storage.ScheduleRepo
	settings  *storage.SettingsRepo
	events    *eventlog.Logger
	log       zerolog.Logger
	interval  time.Duration

	mu           sync.Mutex
	override     *Override
	lastExpected *bool
	// pending is a relay change that was asked for and did not happen (the
	// board refused, or safety blocked it). The tick tries it again, no more
	// often than retryEvery, until it goes through or something newer
	// replaces it: a failed lights-off must not leave the rack lit all night.
	pending   *pendingSwitch
	nextRetry time.Time
}

type pendingSwitch struct {
	on            bool
	actor, reason string
}

// retryEvery spaces out retries of a failed switch, so a board that is down
// for an hour does not fill the event log.
const retryEvery = time.Minute

// NewService returns the rack lighting scheduler (relay LightsChannel).
func NewService(d Deps) *Service { return newService(lightsInstance, d) }

// NewFanService returns the same scheduler bound to the circulation fans
// (relay FansChannel).
func NewFanService(d Deps) *Service { return newService(fansInstance, d) }

func newService(inst Instance, d Deps) *Service {
	interval := d.Interval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &Service{inst: inst,
		mgr: d.Manager, safety: d.Safety, schedules: d.Schedules, settings: d.Settings,
		events: d.Events, log: d.Log, interval: interval}
}

// EnsureDefault seeds the instance's default schedule when it has none.
func (s *Service) EnsureDefault(timezone string) error {
	existing, err := s.schedules.GetByKey(s.inst.ScheduleKey)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil
	}
	rule, _ := json.Marshal(s.inst.Default)
	return s.schedules.Upsert(storage.ScheduleRow{ScheduleKey: s.inst.ScheduleKey, Name: s.inst.ScheduleName,
		Type: s.inst.ScheduleType, Enabled: true, Timezone: timezone, RuleJSON: string(rule),
		MissedRunPolicy: "restore_current_expected_state"})
}

func (s *Service) Start(ctx context.Context) {
	s.restoreOverride(ctx)
	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		s.tick(ctx) // restore expected state immediately at startup (spec §12.2)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.tick(ctx)
			}
		}
	}()
}

// restoreOverride reloads a persisted manual override and re-applies it.
// An override whose expiry passed while the daemon was down is dropped and
// the schedule takes over on the first tick.
func (s *Service) restoreOverride(ctx context.Context) {
	raw, ok, err := s.settings.Get(s.inst.OverrideKey)
	if err != nil {
		s.log.Error().Err(err).Msg(s.inst.Label + ": cannot read persisted override")
		return
	}
	if !ok {
		return
	}
	var o *Override
	if err := json.Unmarshal([]byte(raw), &o); err != nil || o == nil {
		return
	}
	if o.Mode != ModeOn && o.Mode != ModeOff {
		return
	}
	if o.Until != nil && time.Now().After(*o.Until) {
		s.persistOverride(nil)
		s.events.Info(s.inst.Label+"_override_expired", s.inst.Label+" override expired during downtime; returning to schedule", o.Actor, nil)
		return
	}
	s.mu.Lock()
	s.override = o
	s.mu.Unlock()
	s.apply(ctx, o.Mode == ModeOn, o.Actor, "manual "+s.inst.Label+" override restored after restart")
	s.events.Info(s.inst.Label+"_override_restored", fmt.Sprintf("%s override (%s) restored after restart", s.inst.Label, o.Mode),
		o.Actor, map[string]any{"until": o.Until})
}

// persistOverride stores the current override (nil clears it).
func (s *Service) persistOverride(o *Override) {
	body, err := json.Marshal(o)
	if err == nil {
		err = s.settings.Set(s.inst.OverrideKey, string(body))
	}
	if err != nil {
		s.log.Error().Err(err).Msg(s.inst.Label + ": cannot persist override")
	}
}

// tick decides under the lock and acts outside it: an expired override is
// dropped, and the relay is switched only on a schedule transition (or when
// an expiry hands the relay back to the schedule) with no override standing.
func (s *Service) tick(ctx context.Context) {
	sch, err := s.loadSchedule()
	if err != nil {
		s.log.Error().Err(err).Msg(s.inst.Label + ": cannot load schedule")
		return
	}

	var expected *bool
	if sch != nil && sch.Enabled {
		v := evaluate(*sch, time.Now())
		expected = &v
	}

	s.mu.Lock()
	var expired *Override
	if s.override != nil && s.override.Until != nil && time.Now().After(*s.override.Until) {
		expired = s.override
		s.override = nil
	}
	changed := expected != nil && (s.lastExpected == nil || *s.lastExpected != *expected)
	// An expiry returns the relay to the schedule even with no transition.
	switchRelay := expected != nil && s.override == nil && (changed || expired != nil)
	if expected != nil {
		exp := *expected
		s.lastExpected = &exp
	}
	s.mu.Unlock()

	if expired != nil {
		s.persistOverride(nil)
		s.events.Info(s.inst.Label+"_override_expired", s.inst.Label+" override expired; returning to schedule", expired.Actor, nil)
	}
	if switchRelay {
		reason := "scheduled transition"
		if expired != nil {
			reason = "override expired"
		}
		s.apply(ctx, *expected, "schedule", reason)
		return
	}
	// Nothing new to do this tick: try again whatever did not go through.
	s.mu.Lock()
	retry := s.pending
	due := retry != nil && !time.Now().Before(s.nextRetry)
	s.mu.Unlock()
	if due {
		s.apply(ctx, retry.on, retry.actor, retry.reason)
	}
}

// Reassert asks for the relay to be put back to what the override or the
// schedule says, on the next tick. Called after an emergency stop is reset:
// the stop switched the relay off without this service knowing.
func (s *Service) Reassert() {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.override != nil:
		s.pending = &pendingSwitch{on: s.override.Mode == ModeOn, actor: s.override.Actor, reason: "restored after emergency stop reset"}
	case s.lastExpected != nil:
		s.pending = &pendingSwitch{on: *s.lastExpected, actor: "schedule", reason: "restored after emergency stop reset"}
	default:
		return
	}
	s.nextRetry = time.Time{}
}

// settle records how an attempted switch came out: a failure is kept for the
// tick to retry, a success clears whatever was waiting.
func (s *Service) settle(on bool, actor, reason string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.pending = nil
		return
	}
	s.pending = &pendingSwitch{on: on, actor: actor, reason: reason}
	s.nextRetry = time.Now().Add(retryEvery)
}

// apply switches the relay. It returns an error when the relay did not move
// (blocked by safety, or the board refused); the scheduler tick ignores it
// and tries again, a manual command reports it to the person who pressed.
func (s *Service) apply(ctx context.Context, on bool, actor, reason string) error {
	state := relay.Off
	if on {
		state = relay.On
	}
	if err := s.safety.Authorize(s.inst.Channel, state); err != nil {
		s.log.Warn().Err(err).Msg(s.inst.Label + ": command blocked by safety")
		err = fmt.Errorf("blocked by safety: %w", err)
		s.settle(on, actor, reason, err)
		return err
	}
	if _, err := s.mgr.SetRelay(ctx, s.inst.Channel, state, actor, reason, 0); err != nil {
		s.events.Error(s.inst.Label+"_command_failed", s.inst.Label+" relay command failed", actor,
			eventlog.WithUser(map[string]any{"error": err.Error()}, devices.RequesterFrom(ctx)))
		err = fmt.Errorf("relay did not switch: %w", err)
		s.settle(on, actor, reason, err)
		return err
	}
	s.settle(on, actor, reason, nil)
	return nil
}

// SetOverride handles manual on/off. ModeAuto clears the override and
// reapplies the scheduled state. actor is the screen label; the person who
// asked, if any, comes from ctx and goes on the relay action and the event.
func (s *Service) SetOverride(ctx context.Context, mode Mode, actor string, expiresMinutes int) error {
	switch mode {
	case ModeOn, ModeOff:
		var until *time.Time
		if expiresMinutes > 0 {
			t := time.Now().Add(time.Duration(expiresMinutes) * time.Minute)
			until = &t
		}
		o := &Override{Mode: mode, Until: until, Actor: actor, Since: time.Now().UTC()}
		s.mu.Lock()
		s.override = o
		s.mu.Unlock()
		s.persistOverride(o)
		applyErr := s.apply(ctx, mode == ModeOn, actor, "manual "+s.inst.Label+" override")
		s.events.Info(s.inst.Label+"_override", fmt.Sprintf("%s manually forced %s", s.inst.Label, mode), actor,
			eventlog.WithUser(map[string]any{"expires_minutes": expiresMinutes}, devices.RequesterFrom(ctx)))
		if applyErr != nil {
			// The override stands (it is what the operator asked for and the
			// tick keeps trying), but the press must not look like it worked.
			return fmt.Errorf("%s set to %s, but %v", s.inst.Label, mode, applyErr)
		}
		return nil
	case ModeAuto:
		s.mu.Lock()
		had := s.override != nil
		s.override = nil
		expected := s.lastExpected
		s.mu.Unlock()
		if had {
			s.persistOverride(nil)
			s.events.Info(s.inst.Label+"_override_cleared", s.inst.Label+" override cleared; returning to schedule", actor,
				eventlog.WithUser(nil, devices.RequesterFrom(ctx)))
		}
		if expected != nil {
			if err := s.apply(ctx, *expected, "schedule", "override cleared"); err != nil {
				return fmt.Errorf("%s back on its schedule, but %v", s.inst.Label, err)
			}
		}
		return nil
	default:
		return fmt.Errorf(`mode must be "on", "off", or "auto"`)
	}
}

type StatusView struct {
	State      string      `json:"state"` // scheduled_on | off | manual_on | manual_off | disabled
	RelayState relay.State `json:"relay_state"`
	Override   *Override   `json:"override,omitempty"`
	Schedule   *Schedule   `json:"schedule,omitempty"`
}

func (s *Service) Status(ctx context.Context) StatusView {
	view := StatusView{}
	if info, err := s.mgr.GetRelay(ctx, s.inst.Channel); err == nil {
		view.RelayState = info.State
	} else {
		view.RelayState = relay.Unknown
	}
	sch, err := s.loadSchedule()
	if err == nil && sch != nil {
		view.Schedule = sch
	}

	s.mu.Lock()
	override := s.override
	s.mu.Unlock()

	switch {
	case override != nil:
		view.State = "manual_" + string(override.Mode)
		o := *override
		view.Override = &o
	case sch == nil || !sch.Enabled:
		view.State = "disabled"
	case evaluate(*sch, time.Now()):
		view.State = "scheduled_on"
	default:
		view.State = "off"
	}
	return view
}

func (s *Service) GetSchedule() (*Schedule, error) { return s.loadSchedule() }

// ErrInvalidSchedule refuses a schedule that does not validate; other
// PutSchedule errors are storage failures.
var ErrInvalidSchedule = fault.NewKind(fault.Invalid, "invalid schedule")

func (s *Service) PutSchedule(sch Schedule, actor string) error {
	if err := sch.Validate(); err != nil {
		return fault.Refuse(ErrInvalidSchedule, "%v", err)
	}
	rule, err := json.Marshal(sch.Rule)
	if err != nil {
		return err
	}
	if err := s.schedules.Upsert(storage.ScheduleRow{ScheduleKey: s.inst.ScheduleKey, Name: s.inst.ScheduleName,
		Type: s.inst.ScheduleType, Enabled: sch.Enabled, Timezone: sch.Timezone, RuleJSON: string(rule),
		MissedRunPolicy: "restore_current_expected_state"}); err != nil {
		return err
	}
	s.events.Info(s.inst.Label+"_schedule_updated", s.inst.Label+" schedule updated", actor,
		map[string]any{"on": sch.OnTime, "off": sch.OffTime, "enabled": sch.Enabled})
	// Force re-evaluation on the next tick as a fresh transition.
	s.mu.Lock()
	s.lastExpected = nil
	s.mu.Unlock()
	return nil
}

func (s *Service) loadSchedule() (*Schedule, error) {
	row, err := s.schedules.GetByKey(s.inst.ScheduleKey)
	if err != nil || row == nil {
		return nil, err
	}
	var rule Rule
	if err := json.Unmarshal([]byte(row.RuleJSON), &rule); err != nil {
		return nil, fmt.Errorf("bad %s rule: %w", s.inst.Label, err)
	}
	return &Schedule{Enabled: row.Enabled, Timezone: row.Timezone, Rule: rule}, nil
}

// evaluate reports whether the lights should be on at t under the schedule.
// Windows may span midnight (on 20:00, off 06:00). The day filter applies to
// the calendar day of t; for overnight photoperiods use daily (no day list).
func evaluate(sch Schedule, t time.Time) bool {
	loc, err := time.LoadLocation(sch.Timezone)
	if err != nil {
		loc = time.UTC
	}
	n := t.In(loc)
	if !clock.OnDay(sch.Days, n) {
		return false
	}
	on, err1 := clock.ParseHHMM(sch.OnTime)
	off, err2 := clock.ParseHHMM(sch.OffTime)
	if err1 != nil || err2 != nil || on == off {
		return false
	}
	return clock.InWindow(clock.MinuteOfDay(n), on, off)
}
