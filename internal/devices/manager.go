// Package devices owns hardware drivers and is the only layer allowed to
// touch them (spec §3.1). All relay changes flow through Manager.SetRelay so
// every action is logged and timeouts are enforced in one place.
package devices

import (
	"context"
	"errors"
	"fmt"
	"propagation-controller/internal/devices/health"
	"sync"
	"time"

	"propagation-controller/internal/bus"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// Relay assignments — AS BUILT (propagation_wiring.html Rev A, verified on
// the bench 2026-11-09). Numbers here are the spec's 1-indexed channels; the
// Numato driver maps N → N-1 on the wire, so software 8 = silkscreen 7.
//
//	wire 0-2  valves 1-3 (12 V)      software 1-3
//	wire 3    fans, ganged (12→5 V)  software 4
//	wire 4-5  spare                  software 5-6 (5 reserved for a 4th valve)
//	wire 6    pump (120 VAC)         software 7
//	wire 7    T5 lights (120 VAC)    software 8
//
// All circulation fans are ganged on one relay — they're single-speed units
// and a simple on/off toggle is all they need. Lights are rack-wide: one relay,
// one schedule, all eight fixtures on or off together.
var defaultAssignments = map[int]string{
	1: "Solenoid Valve 1 (Shelf 1)",
	2: "Solenoid Valve 2 (Shelf 2)",
	3: "Solenoid Valve 3 (Shelf 3)",
	4: "Circulation fans",
	5: "Spare (reserved: Solenoid Valve 4)",
	6: "Spare",
	7: "Hydrofarm pump (120 VAC)",
	8: "T5 grow lights (120 VAC)",
}

const (
	LightsChannel = 8
	PumpChannel   = 7
	FansChannel   = 4
)

// SafeOffChannels are forced off at startup, shutdown, and by the watchdog's
// forced safe state (spec §12.2): valves, fans, spares, and the pump — every
// channel but the lights, which the lighting module owns. The Numato holds
// its last state on external 12 V, so an open valve or a running fan with
// nobody driving it is a real hazard.
func SafeOffChannels() []int { return []int{1, 2, 3, FansChannel, 5, 6, PumpChannel} }

// ChannelName is a relay channel's job as wired ("" for a channel outside
// 1..8).
func ChannelName(ch int) string { return defaultAssignments[ch] }

// IsWateringChannel reports whether the irrigation engine drives a channel:
// the three shelf valves, the spare reserved for a fourth, and the pump.
// Raw commands on them are refused while a cycle is running.
func IsWateringChannel(ch int) bool {
	switch ch {
	case 1, 2, 3, 5, PumpChannel:
		return true
	}
	return false
}

type RelayInfo struct {
	Channel int         `json:"channel"`
	Name    string      `json:"name"`
	State   relay.State `json:"state"`
}

type Manager struct {
	ctrl       relay.Controller
	driverName string
	actions    *storage.RelayActionRepo
	deviceRepo *storage.DeviceRepo
	events     *eventlog.Logger
	simulation bool

	hub *bus.Hub

	mu     sync.Mutex
	timers map[int]*time.Timer
	// lastStatus is the controller status last written to the device
	// registry; syncHealth updates the registry when the driver's health
	// changes (reopen after a USB drop, or a drop itself).
	lastStatus string
}

// Deps is what a Manager drives and records to.
type Deps struct {
	Controller relay.Controller
	Driver     string // the controller's driver name, for the device registry
	Actions    *storage.RelayActionRepo
	Devices    *storage.DeviceRepo
	Events     *eventlog.Logger
	Simulation bool
	Hub        *bus.Hub // may be nil
}

func NewManager(d Deps) *Manager {
	return &Manager{
		ctrl:       d.Controller,
		driverName: d.Driver,
		actions:    d.Actions,
		deviceRepo: d.Devices,
		events:     d.Events,
		simulation: d.Simulation,
		hub:        d.Hub,
		timers:     map[int]*time.Timer{},
	}
}

// Start opens the relay controller, registers devices, and applies the safe
// startup state: everything but the lights forced off (spec §12.2).
func (m *Manager) Start(ctx context.Context) error {
	if err := m.ctrl.Open(ctx); err != nil {
		m.registerDevices("offline")
		m.lastStatus = "offline"
		m.events.Error("relay_controller_offline",
			"relay controller failed to open; automation must remain suspended", "startup",
			map[string]any{"error": err.Error()})
		return err
	}
	status := "online"
	if m.simulation {
		status = "simulated"
	}
	m.registerDevices(status)
	m.lastStatus = status

	for _, ch := range SafeOffChannels() {
		if _, err := m.SetRelay(ctx, ch, relay.Off, "startup", "safe startup state", 0); err != nil {
			m.events.Error("startup_safe_state_failed",
				fmt.Sprintf("failed to force relay %d off at startup", ch), "startup",
				map[string]any{"channel": ch, "error": err.Error()})
		}
	}
	m.events.Info("startup_safe_state", "pump, valves, fans and spares forced off at startup", "startup", nil)
	return nil
}

// Shutdown forces SafeOffChannels off, cancels pending timeouts, and closes
// the controller (spec §9.4: automatic stop on controller shutdown).
func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	for ch, t := range m.timers {
		t.Stop()
		delete(m.timers, ch)
	}
	m.mu.Unlock()

	for _, ch := range SafeOffChannels() {
		if _, err := m.SetRelay(ctx, ch, relay.Off, "system", "controller shutdown", 0); err != nil {
			m.events.Error("shutdown_safe_state_failed",
				fmt.Sprintf("failed to force relay %d off at shutdown", ch), "system",
				map[string]any{"channel": ch, "error": err.Error()})
		}
	}
	m.ctrl.Close()
}

// SetRelay performs a relay change, durably logs the action, and (for "on"
// with timeoutSeconds > 0) schedules an automatic off. A new command on the
// same channel cancels any pending timeout. actor is the screen or service
// that sent the command; the person who asked, if any, comes from ctx
// (WithRequester) and is logged as requested_by.
func (m *Manager) SetRelay(ctx context.Context, channel int, state relay.State,
	actor, reason string, timeoutSeconds int) (previous relay.State, err error) {

	previous, prevErr := m.ctrl.GetChannel(ctx, channel)
	if prevErr != nil {
		previous = relay.Unknown
	}

	err = m.ctrl.SetChannel(ctx, channel, state)
	m.syncHealth(ctx)

	action := storage.RelayAction{
		RelayChannel:   channel,
		RequestedState: string(state),
		Actor:          actor,
		Success:        err == nil,
	}
	person := RequesterFrom(ctx)
	if person != "" {
		action.RequestedBy = &person
	}
	deviceKey := fmt.Sprintf("relay_%d", channel)
	action.DeviceKey = &deviceKey
	if previous != relay.Unknown {
		p := string(previous)
		action.PreviousState = &p
	}
	if reason != "" {
		action.Reason = &reason
	}
	if err == nil {
		a := string(state)
		action.ActualState = &a
	} else {
		msg := err.Error()
		action.ErrorMessage = &msg
		m.events.Error("relay_command_failed",
			fmt.Sprintf("relay %d -> %s failed", channel, state), actor,
			eventlog.WithUser(map[string]any{"channel": channel, "error": msg}, person))
	}
	if logErr := m.actions.Insert(action); logErr != nil {
		m.events.Error("relay_action_log_failed", "failed to persist relay action", "system",
			map[string]any{"channel": channel, "error": logErr.Error()})
	}
	m.hub.Publish("relay_action", map[string]any{
		"channel": channel, "name": defaultAssignments[channel],
		"state": string(state), "actor": actor, "reason": reason, "success": err == nil,
	})
	if err != nil {
		// An "on" that failed after it was sent may still have switched the
		// relay (the reply was lost, not the command). Nobody now holds a
		// timer for it, so make sure it ends up off. A request that was
		// cancelled before anything was sent needs no such care.
		if state == relay.On && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			m.offAfterFailedOn(channel, 1)
		}
		return previous, err
	}

	m.mu.Lock()
	if t, ok := m.timers[channel]; ok {
		t.Stop()
		delete(m.timers, channel)
	}
	if state == relay.On && timeoutSeconds > 0 {
		var t *time.Timer
		t = time.AfterFunc(time.Duration(timeoutSeconds)*time.Second, func() {
			// t is assigned under m.mu just below; read it the same way.
			m.mu.Lock()
			self := t
			m.mu.Unlock()
			m.expireTimeout(channel, timeoutSeconds, self)
		})
		m.timers[channel] = t
	}
	m.mu.Unlock()

	return previous, nil
}

// failedOnRetries bounds how long the manager keeps trying to switch off a
// relay whose "on" command failed: once every failedOnRetryEvery (a variable
// so tests need not wait for it), this many times.
const failedOnRetries = 12

var failedOnRetryEvery = 5 * time.Second

// offAfterFailedOn schedules an "off" for a channel whose "on" failed in a
// way that may have left it on, and keeps trying while the board is
// unreachable. A later command on the channel replaces it.
func (m *Manager) offAfterFailedOn(channel, attempt int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.timers[channel]; ok {
		t.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(failedOnRetryEvery, func() {
		m.mu.Lock()
		if m.timers[channel] != t {
			m.mu.Unlock()
			return // a newer command owns the channel
		}
		delete(m.timers, channel)
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := m.SetRelay(ctx, channel, relay.Off, "system", "on command failed; making sure the relay is off", 0); err != nil {
			if attempt < failedOnRetries {
				m.offAfterFailedOn(channel, attempt+1)
				return
			}
			m.events.Error("relay_failed_on_not_confirmed_off",
				fmt.Sprintf("relay %d: an on command failed and the relay could not be confirmed off — check hardware", channel),
				"system", map[string]any{"channel": channel, "error": err.Error()})
		}
	})
	m.timers[channel] = t
}

// expireTimeout runs when a relay's timeout fires. self is the timer that
// fired: if a newer command has replaced it, this one does nothing, so an old
// timeout can never switch off a relay that was just turned on again.
func (m *Manager) expireTimeout(channel int, timeoutSeconds int, self *time.Timer) {
	m.mu.Lock()
	if m.timers[channel] != self {
		m.mu.Unlock()
		return
	}
	delete(m.timers, channel)
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reason := fmt.Sprintf("timeout expired after %ds", timeoutSeconds)
	if _, err := m.SetRelay(ctx, channel, relay.Off, "system", reason, 0); err != nil {
		m.events.Error("relay_timeout_off_failed",
			fmt.Sprintf("relay %d failed to turn off after timeout — check hardware", channel),
			"system", map[string]any{"channel": channel, "error": err.Error()})
	}
}

// AllOff turns every channel off (the all-off endpoint and screen shutdown).
func (m *Manager) AllOff(ctx context.Context, actor, reason string) error {
	var firstErr error
	for ch := 1; ch <= relay.NumChannels; ch++ {
		if _, err := m.SetRelay(ctx, ch, relay.Off, actor, reason, 0); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Snapshot returns current channel states with their assigned names.
func (m *Manager) Snapshot(ctx context.Context) ([]RelayInfo, error) {
	states, err := m.ctrl.GetAll(ctx)
	m.syncHealth(ctx)
	if err != nil {
		return nil, err
	}
	infos := make([]RelayInfo, 0, relay.NumChannels)
	for ch := 1; ch <= relay.NumChannels; ch++ {
		state, ok := states[ch]
		if !ok {
			state = relay.Unknown
		}
		infos = append(infos, RelayInfo{Channel: ch, Name: defaultAssignments[ch], State: state})
	}
	return infos, nil
}

func (m *Manager) GetRelay(ctx context.Context, channel int) (RelayInfo, error) {
	state, err := m.ctrl.GetChannel(ctx, channel)
	if err != nil {
		return RelayInfo{}, err
	}
	return RelayInfo{Channel: channel, Name: defaultAssignments[channel], State: state}, nil
}

func (m *Manager) ControllerHealth(ctx context.Context) health.Health {
	return m.ctrl.Health(ctx)
}

// syncHealth mirrors the driver's status into the device registry when it
// changes, so a dropped-and-reopened port shows up in /devices and the
// event log rather than only in the health endpoint.
func (m *Manager) syncHealth(ctx context.Context) {
	status := m.ctrl.Health(ctx).Status
	m.mu.Lock()
	changed := status != m.lastStatus
	m.lastStatus = status
	m.mu.Unlock()
	if !changed {
		return
	}
	m.registerDevices(status)
	if status == "online" || status == "simulated" {
		m.events.Info("relay_controller_recovered", "relay controller reachable again", "system",
			map[string]any{eventlog.DetailStatus: status})
	}
}

func (m *Manager) registerDevices(status string) {
	if err := m.deviceRepo.Upsert(storage.Device{DeviceKey: "relay_controller", Name: "Numato 8-channel USB relay", Type: "relay_controller", Driver: m.driverName, ConfigJSON: "{}", Status: status}); err != nil {
		m.events.Error("device_registry_failed", "failed to register relay controller", "startup",
			map[string]any{"error": err.Error()})
	}
	for ch := 1; ch <= relay.NumChannels; ch++ {
		key := fmt.Sprintf("relay_%d", ch)
		cfg := fmt.Sprintf(`{"channel":%d}`, ch)
		if err := m.deviceRepo.Upsert(storage.Device{DeviceKey: key, Name: defaultAssignments[ch], Type: "relay_channel", Driver: m.driverName, ConfigJSON: cfg, Status: status}); err != nil {
			m.events.Error("device_registry_failed", "failed to register relay channel", "startup",
				map[string]any{"channel": ch, "error": err.Error()})
		}
	}
}
