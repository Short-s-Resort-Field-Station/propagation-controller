// Package irrigation implements the four-zone irrigation engine (spec §9).
//
// Hard rule: only ONE zone may receive water at a time.
// All requests enter a FIFO queue and a single worker drains it, so two
// shelves can never flood simultaneously.
//
// Plumbing model: reservoir → pump → shared manifold → one solenoid per
// shelf. The valve opens just before the pump starts (never pump against a
// closed manifold) and the pump stops just before the valve closes.
package irrigation

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/bus"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/fault"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

// Cycle states (spec §9.2).
const (
	StatePrecheck     = "precheck"
	StateOpeningValve = "opening_valve"
	StateStartingPump = "starting_pump"
	StateFlooding     = "flooding"
	StateStoppingPump = "stopping_pump"
	StateDraining     = "draining"
	StateClosingValve = "closing_valve"

	// Cycle results; the values live in storage, where the SQL uses them.
	ResultComplete  = storage.CycleComplete
	ResultAborted   = storage.CycleAborted
	ResultFailed    = storage.CycleFailed
	ResultLockedOut = storage.CycleLockedOut
)

type Request struct {
	ZoneKey         string `json:"zone_key"`
	DurationSeconds int    `json:"duration_seconds"`
	// DrainOnly opens the shelf's valve for its drain-back time with the pump
	// locked off — "Drain" on the touch screen, for a tray
	// left full by an interrupted cycle. Runs through the same one-shelf queue.
	DrainOnly     bool      `json:"drain_only,omitempty"`
	TriggerType   string    `json:"trigger_type"`
	TriggerSource string    `json:"trigger_source,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	EnqueuedAt    time.Time `json:"enqueued_at"`
	// RequestedBy is the signed-in person who asked for the run or drain
	// ("" for schedules, moisture rules and the engine's own drains and
	// purges). It is stored on the cycle and its relay actions. Not in the
	// JSON: the engine status is a public read.
	RequestedBy string `json:"-"`
}

type ActiveCycle struct {
	CycleID         int64     `json:"cycle_id"`
	ZoneKey         string    `json:"zone_key"`
	State           string    `json:"state"`
	StartedAt       time.Time `json:"started_at"`
	DurationSeconds int       `json:"duration_seconds"`
	TriggerType     string    `json:"trigger_type"`
}

// No-flow defaults. On the real rack a working pump
// takes the 5-gallon reservoir down about 20 points in its first minute and
// the level sensor steps in 0.3-point increments, so one point separates
// "pumping" from "not pumping" with room on both sides. The check runs once,
// at the one-minute mark: later in a long soak the tray overflows back into
// the reservoir and the level flattens out on a healthy pump too.
const (
	DefaultNoFlowAfter   = 60 * time.Second
	DefaultNoFlowMinDrop = 1.0
	// A reading older than this at the one-minute mark says nothing about
	// the pump (the sensor reports every 10 s); the reservoir-offline
	// lockout owns that case.
	noFlowReadingMaxAge = 30 * time.Second
)

type Engine struct {
	mgr      *devices.Manager
	safety   *safety.Supervisor
	zones    *storage.ZoneRepo
	moisture *storage.MoistureRuleRepo
	cycles   *storage.CycleRepo
	readings *storage.ReadingRepo
	events   *eventlog.Logger
	log      zerolog.Logger

	reservoirSensorKey string
	hub                *bus.Hub

	// No-flow rule: once the pump has run noFlowAfter, the reservoir must
	// have dropped at least noFlowMinDrop points from where the flood
	// started, or the flood is aborted and the pump latched out.
	noFlowAfter   time.Duration
	noFlowMinDrop float64

	mu         sync.Mutex
	rootCtx    context.Context
	queue      []*Request
	active     *ActiveCycle
	stopReason string
	// stopUser is the person whose Stop/StopAll set stopReason ("" if none).
	stopUser  string
	cancelRun context.CancelFunc
	wake      chan struct{}
	purges    map[string]*pendingPurge
}

// EngineDeps is what the engine is built from. Hub may be nil (tests, tools).
type EngineDeps struct {
	Manager *devices.Manager
	Safety  *safety.Supervisor
	Zones   *storage.ZoneRepo
	// Moisture gives a shelf's soak time for a run that names no duration.
	Moisture *storage.MoistureRuleRepo
	Cycles   *storage.CycleRepo
	Readings *storage.ReadingRepo
	Events   *eventlog.Logger
	Log      zerolog.Logger
	// ReservoirSensorKey is the level reading the no-flow check watches.
	ReservoirSensorKey string
	Hub                *bus.Hub
}

func NewEngine(d EngineDeps) *Engine {
	return &Engine{
		mgr:                d.Manager,
		safety:             d.Safety,
		zones:              d.Zones,
		moisture:           d.Moisture,
		cycles:             d.Cycles,
		readings:           d.Readings,
		events:             d.Events,
		log:                d.Log,
		reservoirSensorKey: d.ReservoirSensorKey,
		hub:                d.Hub,
		wake:               make(chan struct{}, 1),
		noFlowAfter:        DefaultNoFlowAfter,
		noFlowMinDrop:      DefaultNoFlowMinDrop,
	}
}

// SeedDefaults creates the shelf zones on first boot: three active shelves
// (valves 3–5) plus a disabled fourth for expansion.
func (e *Engine) SeedDefaults() error {
	existing, err := e.zones.List()
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return nil
	}
	// Flood caps sized for the largest pots: soaks can run up to 30 minutes.
	var seed storage.Zone
	if err := SetConfig(&seed, ZoneConfig{DefaultRunSeconds: 60, DrainSeconds: 300,
		PurgeDelaySeconds: 3600, PurgeSeconds: 60}); err != nil {
		return err
	}
	cfg := seed.ConfigJSON
	// Every shelf has its own ZTS-3000 probe (soil_zone_N, seeded by the
	// sensor service), so every zone links to its own moisture key.
	soil1, soil2, soil3 := "soil_zone_1_moisture", "soil_zone_2_moisture", "soil_zone_3_moisture"
	seeds := []storage.Zone{
		{ZoneKey: "zone_1", Name: "Shelf 1", ValveRelayChannel: 1, SoilSensorKey: &soil1,
			Enabled: true, MaxFloodSeconds: 1800, MaxPumpSeconds: 1800, ConfigJSON: cfg},
		{ZoneKey: "zone_2", Name: "Shelf 2", ValveRelayChannel: 2, SoilSensorKey: &soil2,
			Enabled: true, MaxFloodSeconds: 1800, MaxPumpSeconds: 1800, ConfigJSON: cfg},
		{ZoneKey: "zone_3", Name: "Shelf 3", ValveRelayChannel: 3, SoilSensorKey: &soil3,
			Enabled: true, MaxFloodSeconds: 1800, MaxPumpSeconds: 1800, ConfigJSON: cfg},
	}
	for _, z := range seeds {
		if err := e.zones.Insert(z); err != nil {
			return err
		}
	}
	e.events.Info("irrigation_zones_seeded", "default irrigation zones created (3 shelves)", "startup", nil)
	return nil
}

func (e *Engine) Start(ctx context.Context) {
	e.mu.Lock()
	e.rootCtx = ctx
	e.mu.Unlock()
	// A cycle still "running" in the DB was interrupted by a crash or power
	// loss; left alone it would show as a phantom "Watering". The startup
	// safe-state already closed its valve; close the record too.
	// Remember which shelves were mid-cycle: their trays may be full, and a
	// tray left full rots roots, so they are drained automatically.
	interrupted, err := e.cycles.RunningZoneKeys()
	if err != nil {
		e.log.Error().Err(err).Msg("failed to list interrupted cycles")
	}
	if n, err := e.cycles.AbortInterrupted("interrupted by controller restart"); err != nil {
		e.log.Error().Err(err).Msg("failed to abort interrupted cycles")
	} else if n > 0 {
		e.events.Warn("irrigation_cycles_interrupted",
			fmt.Sprintf("%d irrigation cycle(s) were interrupted by a restart and marked aborted; draining the affected shelves", n),
			"startup", map[string]any{"count": n, "zones": interrupted})
	}
	go e.worker(ctx)
	// Recovery drain: valve open for the shelf's own drain time, pump never
	// touched, one shelf at a time through the normal queue. An e-stop or a
	// disabled shelf refuses it, and that refusal is logged.
	for _, zk := range interrupted {
		if _, err := e.Enqueue(Request{ZoneKey: zk, DrainOnly: true, TriggerType: storage.TriggerSystem,
			Reason: "recovery drain after interrupted cycle"}); err != nil {
			e.events.Warn("irrigation_recovery_drain_skipped",
				fmt.Sprintf("zone %s could not be drained after the restart (%v) — tray may still hold water — use Drain", zk, err),
				"startup", map[string]any{eventlog.DetailZone: zk})
			continue
		}
		e.events.Info("irrigation_recovery_drain",
			fmt.Sprintf("zone %s draining after a cycle interrupted by the restart", zk),
			"startup", map[string]any{eventlog.DetailZone: zk})
	}
}

func (e *Engine) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.wake:
		}
		for {
			e.mu.Lock()
			if len(e.queue) == 0 {
				e.mu.Unlock()
				break
			}
			req := e.queue[0]
			e.queue = e.queue[1:]
			runCtx, cancel := context.WithCancel(ctx)
			e.cancelRun = cancel
			e.stopReason, e.stopUser = "", ""
			// Mark active in the same critical section as the pop, so a zone
			// is never momentarily neither queued nor active (Enqueue's
			// duplicate check depends on this).
			e.active = &ActiveCycle{
				ZoneKey: req.ZoneKey, State: StatePrecheck,
				StartedAt: time.Now().UTC(), DurationSeconds: req.DurationSeconds,
				TriggerType: req.TriggerType,
			}
			e.mu.Unlock()

			e.runCycle(runCtx, req)

			e.mu.Lock()
			e.cancelRun = nil
			e.active = nil
			e.mu.Unlock()
			cancel()
		}
	}
}

// Kinds of refusal from Enqueue and Stop, for errors.Is. The message of the
// returned error is the human-readable reason, unchanged.
var (
	ErrUnknownZone    = fault.NewKind(fault.NotFound, "unknown zone")
	ErrInvalidRequest = fault.NewKind(fault.Invalid, "invalid request")
	ErrBusy           = fault.NewKind(fault.Conflict, "zone busy, disabled or locked out")
	ErrNotActive      = fault.NewKind(fault.NotFound, "zone not running or queued")
)

func refuse(kind *fault.Kind, format string, a ...any) error {
	return fault.Refuse(kind, format, a...)
}

// ApplyDefaults fills in the length of a request that names none, so the
// caller can report it:
//
//   - a run: the shelf's soak time (SoakSeconds: the moisture rule's run
//     length, else default_run_seconds, else 60 s);
//   - a purge: the shelf's purge_seconds, capped at MaxPurgeSeconds, refused
//     (ErrBusy) when the shelf's purge is off;
//   - a plain drain keeps 0: runDrain uses the shelf's drain_seconds.
//
// An unknown shelf is left for Enqueue to refuse.
func (e *Engine) ApplyDefaults(req *Request) error {
	isPurge := req.DrainOnly && req.TriggerSource == storage.SourcePurge
	if req.DurationSeconds != 0 || (req.DrainOnly && !isPurge) {
		return nil
	}
	zone, err := e.zones.GetByKey(req.ZoneKey)
	if err != nil || zone == nil {
		return err
	}
	if isPurge {
		zcfg := e.configOrDefaults(zone)
		if zcfg.PurgeSeconds <= 0 {
			return refuse(ErrBusy, "purge is off for this zone (purge_seconds is 0)")
		}
		req.DurationSeconds = min(zcfg.PurgeSeconds, MaxPurgeSeconds)
		return nil
	}
	if req.DurationSeconds < 0 {
		return nil // Enqueue refuses it
	}
	var rule *storage.MoistureRule
	if e.moisture != nil {
		if rule, err = e.moisture.GetByZoneID(zone.ID); err != nil {
			return err
		}
	}
	secs, err := SoakSeconds(zone, rule)
	if err != nil {
		e.log.Warn().Err(err).Msg("run: zone config unreadable; using the fallback soak time")
	}
	req.DurationSeconds = secs
	return nil
}

// Enqueue validates and queues a run request. Duplicate requests for a zone
// that is already active or queued are rejected — one shelf, one slot.
func (e *Engine) Enqueue(req Request) (position int, err error) {
	zone, err := e.zones.GetByKey(req.ZoneKey)
	if err != nil {
		return 0, err
	}
	if zone == nil {
		return 0, refuse(ErrUnknownZone, "unknown zone %q", req.ZoneKey)
	}
	if !zone.Enabled {
		return 0, refuse(ErrBusy, "zone %q is disabled", req.ZoneKey)
	}
	if req.DurationSeconds <= 0 && !req.DrainOnly {
		return 0, refuse(ErrInvalidRequest, "duration_seconds must be > 0")
	}
	if !req.DrainOnly && req.DurationSeconds > zone.MaxFloodSeconds {
		return 0, refuse(ErrInvalidRequest, "duration_seconds %d exceeds zone max flood duration %d",
			req.DurationSeconds, zone.MaxFloodSeconds)
	}
	if req.DrainOnly {
		// A drain holds the valve open and blocks every other shelf for its
		// whole duration, so it is capped at an hour (MaxDrainSeconds, which
		// also bounds every zone's own drain time).
		if req.DurationSeconds < 0 {
			return 0, refuse(ErrInvalidRequest, "duration_seconds must be >= 0")
		}
		if req.DurationSeconds > MaxDrainSeconds {
			return 0, refuse(ErrInvalidRequest, "duration_seconds %d exceeds the drain limit of %d", req.DurationSeconds, MaxDrainSeconds)
		}
	}
	// Fail fast on conditions that would only fail precheck later anyway.
	// A drain never runs the pump, so a pump lockout (reservoir low/offline —
	// the very faults that leave a tray full) must not refuse it. The valve
	// path still honours e-stop via relayOnChecked.
	if !req.DrainOnly {
		if err := e.safety.Authorize(devices.PumpChannel, relay.On); err != nil {
			return 0, refuse(ErrBusy, "%v", err)
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active != nil && e.active.ZoneKey == req.ZoneKey {
		return 0, refuse(ErrBusy, "zone %q is already running", req.ZoneKey)
	}
	for _, q := range e.queue {
		if q.ZoneKey == req.ZoneKey {
			return 0, refuse(ErrBusy, "zone %q is already queued", req.ZoneKey)
		}
	}
	req.EnqueuedAt = time.Now().UTC()
	e.queue = append(e.queue, &req)
	// Position counts the active cycle: position 1 = runs immediately.
	position = len(e.queue)
	if e.active != nil {
		position++
	}
	if position > 1 {
		e.events.Info("irrigation_queued",
			fmt.Sprintf("zone %s queued for irrigation (position %d)", req.ZoneKey, position),
			req.TriggerType, eventlog.WithUser(map[string]any{eventlog.DetailZone: req.ZoneKey, "position": position}, req.RequestedBy))
	}
	select {
	case e.wake <- struct{}{}:
	default:
	}
	return position, nil
}

// Stop aborts the active cycle for a zone, removes it from the queue, or
// cancels its pending post-drain purge. actor is the screen label; the
// person who asked, if any, comes from ctx (devices.WithRequester).
func (e *Engine) Stop(ctx context.Context, zoneKey, actor string) error {
	person := devices.RequesterFrom(ctx)
	e.mu.Lock()
	if e.active != nil && e.active.ZoneKey == zoneKey {
		e.stopReason = fmt.Sprintf("stopped by %s", actor)
		e.stopUser = person
		cancel := e.cancelRun
		e.mu.Unlock()
		cancel()
		return nil
	}
	for i, q := range e.queue {
		if q.ZoneKey == zoneKey {
			e.queue = append(e.queue[:i], e.queue[i+1:]...)
			e.mu.Unlock()
			e.events.Info("irrigation_dequeued",
				fmt.Sprintf("zone %s removed from irrigation queue", zoneKey), actor, eventlog.WithUser(nil, person))
			return nil
		}
	}
	if p := e.purges[zoneKey]; p != nil {
		p.timer.Stop()
		delete(e.purges, zoneKey)
		e.mu.Unlock()
		e.events.Info("irrigation_purge_cancelled",
			fmt.Sprintf("zone %s post-drain purge cancelled", zoneKey), actor,
			eventlog.WithUser(map[string]any{eventlog.DetailZone: zoneKey}, person))
		return nil
	}
	e.mu.Unlock()
	return refuse(ErrNotActive, "zone %q is not running or queued", zoneKey)
}

// StopAll clears the queue, cancels every pending post-drain purge and
// aborts any active cycle: after an e-stop, all-off or shutdown nothing the
// engine had planned may open a valve later. The person who asked, if any,
// comes from ctx.
func (e *Engine) StopAll(ctx context.Context, actor string) {
	person := devices.RequesterFrom(ctx)
	e.mu.Lock()
	cleared := len(e.queue)
	e.queue = nil
	purges := len(e.purges)
	for zk, p := range e.purges {
		p.timer.Stop()
		delete(e.purges, zk)
	}
	var cancel context.CancelFunc
	if e.active != nil {
		e.stopReason = fmt.Sprintf("stop all by %s", actor)
		e.stopUser = person
		cancel = e.cancelRun
	}
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if cleared > 0 || cancel != nil || purges > 0 {
		e.events.Info("irrigation_stop_all", "irrigation queue cleared, pending purges cancelled and active cycle aborted", actor,
			eventlog.WithUser(map[string]any{"queue_cleared": cleared, "purges_cancelled": purges}, person))
	}
}

type EngineStatus struct {
	Active        *ActiveCycle   `json:"active_cycle"`
	Queue         []Request      `json:"queue"`
	PendingPurges []PendingPurge `json:"pending_purges"`
}

func (e *Engine) Status() EngineStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := EngineStatus{Queue: []Request{}, PendingPurges: []PendingPurge{}}
	for zk, p := range e.purges {
		st.PendingPurges = append(st.PendingPurges, PendingPurge{ZoneKey: zk, DueAt: p.due, Seconds: p.secs})
	}
	if e.active != nil {
		a := *e.active
		st.Active = &a
	}
	for _, q := range e.queue {
		st.Queue = append(st.Queue, *q)
	}
	return st
}

// ZoneState reports where a zone stands right now.
func (e *Engine) ZoneState(zoneKey string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active != nil && e.active.ZoneKey == zoneKey {
		return "running"
	}
	for _, q := range e.queue {
		if q.ZoneKey == zoneKey {
			return "queued"
		}
	}
	return "ready"
}
