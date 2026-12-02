package irrigation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// One cycle from the queue: precheck, open the valve, flood, stop the
// pump, drain back, close the valve, record the result.

// runCycle drives one zone through the state machine.
func (e *Engine) runCycle(ctx context.Context, req *Request) {
	// The cycle's relay commands are carried out for whoever asked.
	ctx = devices.WithRequester(ctx, req.RequestedBy)
	zone, err := e.zones.GetByKey(req.ZoneKey)
	if err != nil || zone == nil || !zone.Enabled {
		e.events.Warn(eventlog.EventCycleSkipped,
			fmt.Sprintf("zone %s no longer available; request dropped", req.ZoneKey),
			"system", nil)
		return
	}
	zcfg := e.configOrDefaults(zone)

	duration := min(req.DurationSeconds, zone.MaxFloodSeconds, zone.MaxPumpSeconds)
	var source *string
	if req.DrainOnly {
		// Drain-only cycles are tagged so history and the UI can tell a
		// drain (or a post-drain purge) from a watering (requested duration
		// 0, no pump time).
		drain := storage.SourceDrain
		if req.TriggerSource == storage.SourcePurge {
			drain = storage.SourcePurge
		}
		source = &drain
	} else if req.TriggerSource != "" {
		source = &req.TriggerSource
	}
	cycleID, err := e.cycles.Insert(storage.CycleStart{ZoneID: zone.ID, RequestedSeconds: duration,
		TriggerType: req.TriggerType, TriggerSource: source, RequestedBy: req.RequestedBy,
		ReservoirStart: e.latestValue(e.reservoirSensorKey), MoistureStart: e.latestValue(deref(zone.SoilSensorKey))})
	if err != nil {
		e.log.Error().Err(err).Msg("failed to record irrigation cycle start")
		return
	}

	e.setActive(&ActiveCycle{
		CycleID: cycleID, ZoneKey: zone.ZoneKey, State: StatePrecheck,
		StartedAt: time.Now().UTC(), DurationSeconds: duration, TriggerType: req.TriggerType,
	})
	e.events.Info(eventlog.EventCycleStarted,
		fmt.Sprintf("zone %s (%s) irrigation cycle started, %ds", zone.ZoneKey, zone.Name, duration),
		req.TriggerType, eventlog.WithUser(map[string]any{"cycle_id": cycleID, eventlog.DetailZone: zone.ZoneKey}, req.RequestedBy))

	valveCh := zone.ValveRelayChannel

	if req.DrainOnly {
		e.runDrain(ctx, cycleID, zone, valveCh, zcfg, req)
		return
	}

	// --- precheck (spec §9.3) ---
	if err := e.precheck(zone); err != nil {
		e.finish(cycleID, zone, nil, ResultLockedOut, err.Error(), "")
		return
	}

	// A fresh flood supersedes any purge still pending from the last one.
	e.cancelPurge(zone.ZoneKey)

	// One shelf floods at a time: a valve left open on another shelf (a raw
	// relay command, a cycle that died) would take water from this flood.
	if err := e.closeOtherValves(ctx, zone); err != nil {
		e.finish(cycleID, zone, nil, ResultFailed, "", err.Error())
		return
	}

	// --- open valve, then pump: never pump against a closed manifold ---
	e.setState(StateOpeningValve)
	// Valve backstop timeout: even if this process dies mid-cycle, the relay
	// timer closes the valve.
	valveBackstop := duration + zcfg.DrainSeconds + 30
	if err := e.relayOnChecked(ctx, valveCh, valveBackstop); err != nil {
		// The command may have reached the board even though it reported
		// failure; a valve nobody is timing must not stay open.
		e.relayOff(ctx, valveCh, "valve open failed; making sure it is closed")
		e.finish(cycleID, zone, nil, ResultFailed, "", "valve open failed: "+err.Error())
		return
	}

	e.setState(StateStartingPump)
	pumpBackstop := duration + 15
	// Tell the supervisor the pump is ours from here until we report it
	// stopped: a pump found on without this claim (e.g. after a relay
	// outage) is an orphan it may switch off.
	e.safety.SetPumpExpected(true)
	if err := e.relayOnChecked(ctx, devices.PumpChannel, pumpBackstop); err != nil {
		// A pump-on whose reply was lost may still have started the pump.
		// Stop it before the valve closes, or it runs against a closed
		// manifold until the supervisor's runtime limit.
		e.relayOff(ctx, devices.PumpChannel, "pump start failed; making sure it is off")
		e.safety.SetPumpExpected(false)
		e.relayOff(ctx, valveCh, "cycle failed before pump start")
		e.finish(cycleID, zone, nil, ResultFailed, "", "pump start failed: "+err.Error())
		return
	}

	// --- flooding ---
	e.setState(StateFlooding)
	floodStart := time.Now()
	floodErr := e.flood(ctx, zone, valveCh, zcfg, time.Duration(duration)*time.Second)
	actual := int(time.Since(floodStart).Seconds())

	// --- stop pump first, then close valve (effectively together) ---
	e.setState(StateStoppingPump)
	pumpOffErr := e.relayOff(ctx, devices.PumpChannel, "irrigation cycle ending")
	e.safety.SetPumpExpected(false)

	if floodErr != nil {
		e.abortFlood(ctx, cycleID, zone, valveCh, zcfg, floodErr, pumpOffErr, actual)
		return
	}

	interrupted, valveOffErr := e.drainAndClose(ctx, zone, valveCh, zcfg.DrainSeconds)
	// A Stop during the drain means the operator is done with this shelf:
	// no purge an hour later.
	if valveOffErr == nil && !interrupted {
		e.schedulePurge(zone, zcfg)
	}

	if pumpOffErr != nil || valveOffErr != nil {
		e.finish(cycleID, zone, &actual, ResultFailed, "",
			"relay off failed: "+errText(pumpOffErr)+errText(valveOffErr))
		return
	}
	if interrupted {
		// The flood itself finished; a Stop during drain-back is still an
		// abort — the tray was not given its full drain.
		e.finish(cycleID, zone, &actual, ResultAborted, e.takeStopReason("drain stopped"), "")
		return
	}
	e.finish(cycleID, zone, &actual, ResultComplete, "", "")
}

// abortFlood ends a cycle whose flood was cut short (Stop, e-stop, a safety
// rule, reservoir low). The pump is already off. Ebb-and-flow: an aborted
// flood still drains back, so holding the valve open returns the tray to the
// reservoir, which is exactly what a reservoir-low abort needs (slamming the
// valve shut leaves the tray full). A second Stop, or e-stop, cuts the drain
// short. The cycle is recorded as aborted with the stop reason. ctx is the
// (already cancelled) cycle context: only the person it carries is used.
func (e *Engine) abortFlood(ctx context.Context, cycleID int64, zone *storage.Zone, valveCh int, zcfg ZoneConfig,
	floodErr, pumpOffErr error, actual int) {
	reason := e.takeStopReason(floodErr.Error())
	var valveOffErr error
	if e.canDrain(valveCh) {
		e.events.Warn("irrigation_abort_draining",
			fmt.Sprintf("zone %s flood aborted (%s); draining back for %ds before closing valve", zone.ZoneKey, reason, zcfg.DrainSeconds),
			"system", map[string]any{eventlog.DetailZone: zone.ZoneKey, "cycle_id": cycleID})
		drainCtx := devices.WithRequester(e.rootCtx, devices.RequesterFrom(ctx))
		_, valveOffErr = e.drainAndClose(drainCtx, zone, valveCh, zcfg.DrainSeconds)
		// As after a normal flood, a valve that failed to close is not
		// re-opened for a purge.
		if valveOffErr == nil {
			e.schedulePurge(zone, zcfg)
		}
	} else {
		// E-stop, all-off, or a manual valve command already closed the
		// valve (or forbids opening it): waiting out a "drain" with the
		// valve shut is dishonest, so close now and say so.
		e.events.Warn("irrigation_abort_no_drain",
			fmt.Sprintf("zone %s flood aborted (%s); valve closed without drain-back — tray may hold water — use Drain", zone.ZoneKey, reason),
			"system", map[string]any{eventlog.DetailZone: zone.ZoneKey, "cycle_id": cycleID})
		e.setState(StateClosingValve)
		valveOffErr = e.relayOff(ctx, valveCh, "irrigation aborted; no drain")
	}
	// The abort reason stays the cause; a relay that failed to turn off
	// on the way out is recorded with it, as on the normal path.
	relayErr := ""
	if pumpOffErr != nil || valveOffErr != nil {
		relayErr = "relay off failed: " + errText(pumpOffErr) + errText(valveOffErr)
	}
	e.finish(cycleID, zone, &actual, ResultAborted, reason, relayErr)
}

// runDrain is a drain-only cycle: the valve opens for the drain time (the
// request's, else the shelf's, else 300 s), the pump is never touched, and
// the valve closes.
func (e *Engine) runDrain(ctx context.Context, cycleID int64, zone *storage.Zone, valveCh int, zcfg ZoneConfig, req *Request) {
	drainFor := zcfg.DrainSeconds
	if req.DurationSeconds > 0 {
		drainFor = req.DurationSeconds
	}
	if drainFor <= 0 {
		drainFor = 300
	}
	e.setState(StateOpeningValve)
	if err := e.relayOnChecked(ctx, valveCh, drainFor+30); err != nil {
		e.finish(cycleID, zone, nil, ResultFailed, "", "valve open failed: "+err.Error())
		return
	}
	zero := 0
	interrupted, err := e.drainAndClose(ctx, zone, valveCh, drainFor)
	switch {
	case err != nil:
		e.finish(cycleID, zone, &zero, ResultFailed, "", "valve close failed: "+err.Error())
	case interrupted:
		e.finish(cycleID, zone, &zero, ResultAborted, e.takeStopReason("drain stopped"), "")
	default:
		e.finish(cycleID, zone, &zero, ResultComplete, "", "")
	}
}

// takeStopReason returns the Stop/StopAll reason recorded for the active
// cycle, or fallback if the cycle ended for another reason.
func (e *Engine) takeStopReason(fallback string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopReason != "" {
		return e.stopReason
	}
	return fallback
}

// canDrain reports whether an abort-drain makes sense: the valve must still
// be open (nothing else closed it) and safety must allow it to be open.
func (e *Engine) canDrain(valveCh int) bool {
	if err := e.safety.Authorize(valveCh, relay.On); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := e.mgr.GetRelay(ctx, valveCh)
	return err == nil && info.State == relay.On
}

// drainAndClose holds the valve open for drainSeconds (interruptible by a
// Stop/e-stop through a fresh cancel installed as the active cycle's), then
// closes it. Reports whether the wait was cut short, and the valve-off
// error, if any.
func (e *Engine) drainAndClose(parent context.Context, zone *storage.Zone, valveCh, drainSeconds int) (interrupted bool, err error) {
	if drainSeconds > 0 {
		e.setState(StateDraining)
		drainCtx, cancel := context.WithCancel(parent)
		e.mu.Lock()
		e.cancelRun = cancel
		e.mu.Unlock()
		interrupted = e.holdValveOpen(drainCtx, zone, valveCh, time.Duration(drainSeconds)*time.Second)
		cancel()
	}
	e.setState(StateClosingValve)
	return interrupted, e.relayOff(parent, valveCh, "irrigation cycle complete")
}

// holdValveOpen waits out the drain window. It ends early, reporting
// interrupted, on cancellation or when the valve reads off — all-off, a
// relay timeout, or a manual command closed it, and "draining" with a shut
// valve is a lie that would also block the queue.
func (e *Engine) holdValveOpen(ctx context.Context, zone *storage.Zone, valveCh int, d time.Duration) (interrupted bool) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return true
		case <-timer.C:
			return false
		case <-tick.C:
			info, err := e.mgr.GetRelay(ctx, valveCh)
			if err != nil || info.State == relay.On {
				continue
			}
			e.mu.Lock()
			if e.stopReason == "" {
				e.stopReason = "valve closed during drain-back"
			}
			e.mu.Unlock()
			e.events.Warn("irrigation_drain_cut_short",
				fmt.Sprintf("zone %s valve closed during drain-back — tray may hold water — use Drain", zone.ZoneKey),
				"system", map[string]any{eventlog.DetailZone: zone.ZoneKey})
			return true
		}
	}
}

// flood waits out the flood duration while watching for aborts, safety
// lockouts/e-stop, the optional moisture target, and — about once a second —
// the valve and pump relays themselves: a manual command or a timeout that
// closes the valve under a running pump dead-heads it against the manifold,
// and a pump that reads off is not flooding.
func (e *Engine) flood(ctx context.Context, zone *storage.Zone, valveCh int, zcfg ZoneConfig, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	lastRelayCheck := time.Now()
	floodStart := time.Now()
	startLevel := e.latestValue(e.reservoirSensorKey)
	noFlowChecked := e.noFlowAfter <= 0 || startLevel == nil
	for {
		select {
		case <-ctx.Done():
			return errors.New("cycle stopped")
		case <-timer.C:
			return nil
		case <-tick.C:
			if !noFlowChecked && time.Since(floodStart) >= e.noFlowAfter {
				noFlowChecked = true
				if err := e.checkPumpFlow(zone, *startLevel, floodStart); err != nil {
					return err
				}
			}
			if err := e.safety.Authorize(devices.PumpChannel, relay.On); err != nil {
				return fmt.Errorf("safety abort: %w", err)
			}
			if time.Since(lastRelayCheck) >= time.Second {
				lastRelayCheck = time.Now()
				if err := e.checkFloodRelays(ctx, valveCh); err != nil {
					return err
				}
			}
			if zcfg.TargetMoisture != nil && zone.SoilSensorKey != nil {
				if v := e.latestValue(*zone.SoilSensorKey); v != nil && *v >= *zcfg.TargetMoisture {
					e.events.Info("irrigation_moisture_target",
						fmt.Sprintf("zone %s reached moisture target %.1f (reading %.1f); ending flood early",
							zone.ZoneKey, *zcfg.TargetMoisture, *v),
						"system", map[string]any{eventlog.DetailZone: zone.ZoneKey})
					return nil
				}
			}
		}
	}
}

// checkPumpFlow is the no-flow rule: the pump has run for noFlowAfter and the
// reservoir should be visibly lower than when the flood began. If it is not,
// the pump is moving no water (dead pump, lost prime, blocked or kinked line,
// stuck valve): latch the pump out and abort. The lockout event is what
// pushes to phones. No fresh reading taken since the pump started means no
// verdict.
func (e *Engine) checkPumpFlow(zone *storage.Zone, startLevel float64, floodStart time.Time) error {
	latest, err := e.readings.Latest(e.reservoirSensorKey)
	if err != nil || latest == nil || latest.ReadAt.Before(floodStart) ||
		time.Since(latest.ReadAt) > noFlowReadingMaxAge {
		return nil
	}
	if startLevel-latest.Value >= e.noFlowMinDrop {
		return nil
	}
	reason := fmt.Sprintf("pump ran %ds on %s and the reservoir did not go down (%.1f%% at start, %.1f%% now)",
		int(e.noFlowAfter.Seconds()), zone.Name, startLevel, latest.Value)
	e.safety.ReportPumpNoFlow(reason)
	return errors.New("no flow: " + reason)
}

// checkFloodRelays aborts the flood if the valve or pump no longer reads on.
// A read error is not an abort: the supervisor owns the unreachable-board
// case and the relays hold their last state.
func (e *Engine) checkFloodRelays(ctx context.Context, valveCh int) error {
	for _, ch := range []int{valveCh, devices.PumpChannel} {
		info, err := e.mgr.GetRelay(ctx, ch)
		if err != nil {
			return nil
		}
		if info.State != relay.On {
			return fmt.Errorf("relay %d (%s) read %s during flood", ch, devices.ChannelName(ch), info.State)
		}
	}
	return nil
}

// precheck implements spec §9.3. The safety supervisor covers e-stop, global
// reservoir, and pump lockouts; the zone-specific minimum is checked here.
func (e *Engine) precheck(zone *storage.Zone) error {
	if err := e.safety.Authorize(devices.PumpChannel, relay.On); err != nil {
		return err
	}
	if zone.MinReservoirLevel != nil {
		level := e.latestValue(e.reservoirSensorKey)
		if level == nil {
			return fmt.Errorf("zone %s requires reservoir level >= %.1f but no reading is available",
				zone.ZoneKey, *zone.MinReservoirLevel)
		}
		if *level < *zone.MinReservoirLevel {
			return fmt.Errorf("reservoir %.1f below zone minimum %.1f", *level, *zone.MinReservoirLevel)
		}
	}
	return nil
}

func (e *Engine) relayOnChecked(ctx context.Context, channel, timeoutSeconds int) error {
	if err := e.safety.Authorize(channel, relay.On); err != nil {
		return err
	}
	_, err := e.mgr.SetRelay(ctx, channel, relay.On, "system", "irrigation cycle", timeoutSeconds)
	return err
}

// closeOtherValves closes any other shelf's valve that reads open before this
// shelf floods. A valve that cannot be read is left alone (the supervisor owns
// an unreachable board); one that reads open and will not close fails the cycle.
func (e *Engine) closeOtherValves(ctx context.Context, zone *storage.Zone) error {
	zones, err := e.zones.List()
	if err != nil {
		return nil // the flood's own checks still apply
	}
	for _, other := range zones {
		ch := other.ValveRelayChannel
		if other.ZoneKey == zone.ZoneKey || ch == zone.ValveRelayChannel {
			continue
		}
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		info, err := e.mgr.GetRelay(readCtx, ch)
		cancel()
		if err != nil || info.State != relay.On {
			continue
		}
		e.events.Warn("irrigation_other_valve_closed",
			fmt.Sprintf("zone %s valve was open when zone %s was about to flood; closing it so one shelf floods at a time", other.ZoneKey, zone.ZoneKey),
			"system", map[string]any{eventlog.DetailZone: other.ZoneKey})
		if err := e.relayOff(ctx, ch, "another shelf is about to flood"); err != nil {
			return fmt.Errorf("zone %s valve is open and would not close: %w", other.ZoneKey, err)
		}
	}
	return nil
}

// relayOff turns a cycle's relay off. It must work after the cycle was
// cancelled, so it keeps only ctx's values (the person who asked) and runs
// on its own timeout.
func (e *Engine) relayOff(ctx context.Context, channel int, reason string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, err := e.mgr.SetRelay(ctx, channel, relay.Off, "system", reason, 0)
	if err != nil {
		e.events.Error("irrigation_relay_off_failed",
			fmt.Sprintf("relay %d failed to turn off during irrigation — check hardware", channel),
			"system", map[string]any{"channel": channel, "error": err.Error()})
	}
	return err
}

func (e *Engine) finish(cycleID int64, zone *storage.Zone, actualSeconds *int,
	result, abortReason, errorMessage string) {
	var abort, errMsg *string
	if abortReason != "" {
		abort = &abortReason
	}
	if errorMessage != "" {
		errMsg = &errorMessage
	}
	if err := e.cycles.Finish(cycleID, actualSeconds, result, abort, errMsg,
		e.latestValue(e.reservoirSensorKey), e.latestValue(deref(zone.SoilSensorKey))); err != nil {
		e.log.Error().Err(err).Int64("cycle", cycleID).Msg("failed to record cycle finish")
	}

	msg := fmt.Sprintf("zone %s irrigation %s", zone.ZoneKey, result)
	details := map[string]any{"cycle_id": cycleID, eventlog.DetailZone: zone.ZoneKey, "result": result}
	if abortReason != "" {
		details["abort_reason"] = abortReason
	}
	if errorMessage != "" {
		details["error"] = errorMessage
	}
	if result == ResultAborted {
		e.mu.Lock()
		stoppedBy := e.stopUser
		e.mu.Unlock()
		details = eventlog.WithUser(details, stoppedBy)
	}
	switch result {
	case ResultComplete:
		e.events.Info(eventlog.EventCycleComplete, msg, "system", details)
	case ResultFailed:
		e.events.Error(eventlog.EventCycleFailed, msg, "system", details)
	default:
		e.events.Warn(eventlog.EventCyclePrefix+result, msg, "system", details)
	}
	e.hub.Publish("irrigation_cycle_update", map[string]any{
		"cycle_id": cycleID, "zone_key": zone.ZoneKey, "state": "ended", "result": result,
	})
}

func (e *Engine) setActive(a *ActiveCycle) {
	e.mu.Lock()
	e.active = a
	e.mu.Unlock()
}

func (e *Engine) setState(state string) {
	e.mu.Lock()
	var snapshot *ActiveCycle
	if e.active != nil {
		e.active.State = state
		a := *e.active
		snapshot = &a
	}
	e.mu.Unlock()
	if snapshot != nil {
		e.hub.Publish("irrigation_cycle_update", snapshot)
	}
}

func (e *Engine) latestValue(sensorKey string) *float64 {
	if sensorKey == "" {
		return nil
	}
	latest, err := e.readings.Latest(sensorKey)
	if err != nil || latest == nil {
		return nil
	}
	v := latest.Value
	return &v
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
