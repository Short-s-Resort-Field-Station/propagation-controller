// useUnitState: the live bridge between propagationd and the surfaces. A
// snapshot on load, then server-sent events with polling as a safety net.

import React from 'react';
import { api, eventsStreamUrl } from './api.js';
import {
  buildShelves, buildRackStatus, buildLog, buildReservoir, buildLockouts, buildLatched,
  buildReservoirCutoff, buildRackLighting, buildSpeciesCatalog, RESERVOIR_CUTOFF_DEFAULT,
} from './adapter.js';
import { buildMaintenance, buildAutomation } from './storedSettings.js';
import { loadRackSettings, saveRackSettings } from './rackSettings.js';
import { fmtClock } from '../common/time.js';
import { RACK } from '../common/status.js';
import { ASSIGN_DEFAULTS } from '../common/shelfSettings.js';
import { pollPolicy, pollWait, pushWait } from './pollPolicy.js';

// With SSE connected, pushes drive instant refreshes and polling drops to a
// slow safety net; without it (old proxies, EventSource failure), polling
// carries the load alone. The intervals themselves come from pollPolicy.js:
// slower through the public address, and nothing at all while the page is
// hidden. This is only how often the timer looks.
const POLL_TICK_MS = 2500;
const RULES_EVERY = 12; // moisture rules change rarely; refresh about every 30 s
const SSE_DEBOUNCE_MS = 300;
// The clock ticks on its own, independent of the network.
const CLOCK_MS = 15000;
// How long a rejected-command toast stays up.
export const TOAST_MS = 6000;
// A manual On or Off for the lights or the fans, from any screen, lapses back
// to the schedule after this long. The Controls tab says so.
export const MANUAL_OVERRIDE_MIN = 120;

// The kiosk's Chromium can keep an old page across a daemon upgrade. The
// health build stamp changes with every install; when it does, the page
// reloads itself.
function reloadOnNewBuild(seenRef, health) {
  const b = health && health.build;
  if (!b) return;
  if (seenRef.current && seenRef.current !== b && typeof location !== 'undefined') { location.reload(); return; }
  seenRef.current = b;
}

/**
 * What the surfaces draw, refreshed from the daemon.
 *
 * @typedef {Object} UnitState
 * @property {boolean} ready          the first snapshot has landed
 * @property {'online'|'offline'} connection
 * @property {import('./adapter.js').Shelf[]} shelves
 * @property {Object[]} species       the species register (adapter.buildSpeciesCatalog); empty until it loads
 * @property {number} reservoir       level, %
 * @property {boolean} reservoirOnline false while the level probe is stale or absent
 * @property {number} reservoirCutoff  the pump lockout level, %
 * @property {string} rackStatus      one of RACK in common/status.js
 * @property {string[]} lockouts      active safety lockout keys
 * @property {string[]} latched       lockouts that need a person to reset them
 * @property {Object[]} log           recent events (adapter.buildLog)
 * @property {Object[]} events        the same events as the API sent them, for
 *   screens that word them themselves (the v2 control center)
 * @property {Object[]} lockoutInfo   each active lockout with its facts
 *   ({key, reason, auto, since})
 * @property {string} clock           'HH:MM'
 * @property {string} lastSync        'HH:MM' of the last good refresh, or '—'
 * @property {boolean} estop
 * @property {boolean} maintenance
 * @property {import('./adapter.js').Rack} rack
 * @property {{enabled:boolean, window:?{start:string, end:string}}} automation
 * @property {?{text:string, at:number}} toast  the last rejected command
 *
 * The actions, all attributed to the surface. Shelf actions take a zone key.
 * Each resolves true, or false after toasting the backend's message;
 * loadRack and applyRack reject instead (the Controls tab shows the error).
 * assign resolves 'partial' (still truthy) when the shelf saved but its
 * moisture rule did not, so a screen does not say "Saved".
 *
 * @typedef {Object} UnitActions
 * @property {(zoneKey:string) => Promise<boolean>} water
 * @property {(zoneKey:string) => Promise<boolean>} drain
 * @property {(zoneKey:string) => Promise<boolean>} purge
 * @property {(zoneKey:string) => Promise<boolean>} stop
 * @property {(mode:'on'|'off'|'auto', opts?:{expiresMinutes?:number}) => Promise<boolean>} lights
 * @property {(mode:'on'|'off'|'auto', opts?:{expiresMinutes?:number}) => Promise<boolean>} fans
 * @property {(enabled:boolean) => Promise<boolean>} setAutomation
 * @property {(active:boolean) => Promise<boolean>} setMaintenance
 * @property {(zoneKey:string, enabled:boolean) => Promise<boolean>} setShelfEnabled
 * @property {(zoneKey:string) => Promise<boolean>} unassign
 * @property {(zoneKey:string, fields:Object) => Promise<boolean>} assign
 * @property {() => Promise<boolean>} emergencyStop
 * @property {() => Promise<boolean>} safetyReset
 * @property {(key:string) => Promise<boolean>} clearLockout  one latched lockout (Steward)
 * @property {() => Promise<boolean>} shutdown
 * @property {() => Promise<Object>} loadRack
 * @property {(changes:Object) => Promise<void>} applyRack
 * @property {() => void} dismissToast
 * @property {(message:string, kind?:string) => void} toast  shows a message in
 *   the toast (add-on tabs use it; kind is accepted and not drawn)
 * @property {() => Promise<void>} refresh
 */

/** @type {UnitState} */
const INITIAL_STATE = {
  ready: false,
  connection: 'online',
  shelves: [],
  // The species register for the assign modal and the batch form. Empty
  // until /species answers; nothing stands in for it.
  species: [],
  reservoir: 0,
  // False while the level probe is stale or absent.
  reservoirOnline: false,
  reservoirCutoff: RESERVOIR_CUTOFF_DEFAULT,
  rackStatus: RACK.OPERATIONAL,
  lockouts: [],
  latched: [],
  log: [],
  events: [],
  lockoutInfo: [],
  // Read at mount (see useUnitState), not at import.
  clock: '',
  // Wall-clock time of the last successful refresh ("—" until one lands).
  lastSync: '—',
  estop: false,
  maintenance: false,
  // Rack-wide lights and fans (adapter.buildRackLighting).
  rack: { lightOn: false, lightOverride: null, lightSchedule: { on: '—', off: '—' }, fanOn: false, fanOverride: null, pumpOn: false },
  // Watering automation switch and morning window.
  automation: { enabled: false, window: null },
  // The last rejected command, { text, at } or null.
  toast: null,
};

/** @returns {[UnitState, UnitActions]} */
export function useUnitState(surface /* 'manual_web' | 'manual_touch' */) {
  const [state, setState] = React.useState(() => ({ ...INITIAL_STATE, clock: fmtClock() }));
  const rulesRef = React.useRef({});
  const tickRef = React.useRef(0);
  const rulesDirtyRef = React.useRef(false);
  const speciesLoadedRef = React.useRef(false);
  const seenBuildRef = React.useRef(null);
  // One refresh at a time. A push that arrives mid-refresh sets wantRef and
  // the refresh runs again when the current one finishes, so responses can
  // never land out of order.
  const inflightRef = React.useRef(false);
  const wantRef = React.useRef(false);
  const shelvesRef = React.useRef([]);
  const toastTimer = React.useRef(null);

  // The shared failure path: every rejected mutation lands here.
  const toast = React.useCallback((text) => {
    clearTimeout(toastTimer.current);
    setState((s) => ({ ...s, toast: { text: String(text || 'command rejected'), at: Date.now() } }));
    toastTimer.current = setTimeout(() => {
      setState((s) => (s.toast ? { ...s, toast: null } : s));
    }, TOAST_MS);
  }, []);
  const dismissToast = React.useCallback(() => {
    clearTimeout(toastTimer.current);
    setState((s) => (s.toast ? { ...s, toast: null } : s));
  }, []);

  // The species register is read until it answers once. A failed read is
  // asked again on the next refresh; a reply that cannot be mapped is a bug
  // in buildSpeciesCatalog and is logged.
  const loadSpecies = React.useCallback(() => {
    if (speciesLoadedRef.current) return;
    api.species()
      .then((r) => {
        let species;
        try { species = buildSpeciesCatalog(r); } catch (e) {
          console.error('useUnitState: could not map the species register', e);
          return;
        }
        speciesLoadedRef.current = true;
        setState((s) => ({ ...s, species }));
      }, () => { /* asked again on the next refresh */ });
  }, []);

  const refresh = React.useCallback(async () => {
    if (inflightRef.current) { wantRef.current = true; return; }
    inflightRef.current = true;
    try {
      let snap;
      try {
        const [health, zonesResp, sensorsResp, lighting, relays, eventsResp, safety, settingsResp, fans] =
          await Promise.all([
            api.health(), api.zones(), api.sensors(), api.lighting(),
            api.relays(), api.events(10), api.safety(),
            // A failed settings read must fail the refresh: it must never
            // render as "automation off".
            api.settings(),
            api.fans().catch(() => null),
          ]);
        if (rulesDirtyRef.current || tickRef.current % RULES_EVERY === 0) {
          // A zone with no rule answers {configured:false}. A failed read is
          // not "no rule": the shelf keeps the rule it had, and the next
          // refresh reads the rules again.
          const rules = {};
          let failed = false;
          await Promise.all((zonesResp.zones || []).map(async (z) => {
            try {
              const r = await api.moistureControl(z.zone_key);
              if (r && r.trigger_below != null) rules[z.zone_key] = r;
            } catch {
              failed = true;
              if (rulesRef.current[z.zone_key]) rules[z.zone_key] = rulesRef.current[z.zone_key];
            }
          }));
          rulesRef.current = rules;
          rulesDirtyRef.current = failed;
        }
        tickRef.current++;
        snap = { health, zonesResp, sensorsResp, lighting, relays, eventsResp, safety, settingsResp, fans };
      } catch {
        // The controller did not answer: keep the last readings, say offline.
        setState((s) => ({ ...s, connection: 'offline', clock: fmtClock() }));
        return;
      }

      // Mapping errors are bugs in this file's builders, not an outage.
      // They are logged, and the page keeps its last good state marked stale.
      let next;
      try {
        const { health, zonesResp, sensorsResp, lighting, relays, eventsResp, safety, settingsResp, fans } = snap;
        reloadOnNewBuild(seenBuildRef, health);
        const maintenance = buildMaintenance(settingsResp);
        const shelves = buildShelves({ zonesResp, sensorsResp, rules: rulesRef.current, maintenance });
        const reservoir = buildReservoir(sensorsResp);
        next = {
          shelves,
          reservoir: reservoir.pct,
          reservoirOnline: reservoir.online,
          reservoirCutoff: buildReservoirCutoff(safety),
          rackStatus: buildRackStatus({ health, safety, zonesResp, maintenance }),
          lockouts: buildLockouts(safety),
          latched: buildLatched(safety),
          log: buildLog(eventsResp),
          events: (eventsResp && eventsResp.events) || [],
          lockoutInfo: ((safety && safety.lockouts) || []).filter((l) => l && l.key),
          estop: !!(safety.emergency_stop && safety.emergency_stop.active),
          maintenance,
          automation: buildAutomation(settingsResp),
          rack: buildRackLighting({ lighting, fans, relays }),
        };
      } catch (e) {
        console.error('useUnitState: could not map the controller snapshot', e);
        setState((s) => ({ ...s, connection: 'offline', clock: fmtClock() }));
        return;
      }
      shelvesRef.current = next.shelves;
      const now = fmtClock();
      setState((s) => ({ ...s, ...next, ready: true, connection: 'online', clock: now, lastSync: now }));
      loadSpecies();
    } finally {
      inflightRef.current = false;
      if (wantRef.current) { wantRef.current = false; refresh(); }
    }
  }, [loadSpecies]);

  React.useEffect(() => {
    const policy = pollPolicy(typeof location !== 'undefined' ? location.hostname : '');
    const isHidden = () => typeof document !== 'undefined' && document.visibilityState === 'hidden';
    let lastRefresh = Date.now();
    const kick = () => { lastRefresh = Date.now(); refresh(); };
    kick();

    // SSE: any push schedules a debounced refresh (bursts collapse to one).
    // A hidden page ignores pushes and catches up when it is shown again.
    let sseUp = false;
    let debounce = null;
    let es = null;
    const onPush = () => {
      const wait = pushWait({ policy, hidden: isHidden(), sinceLast: Date.now() - lastRefresh, debounce: SSE_DEBOUNCE_MS });
      if (wait == null) return;
      clearTimeout(debounce);
      debounce = setTimeout(() => { if (!isHidden()) kick(); }, wait);
    };
    if (typeof EventSource !== 'undefined') {
      es = new EventSource(eventsStreamUrl());
      es.onopen = () => { sseUp = true; };
      es.onerror = () => { sseUp = false; };
      ['system_event', 'relay_action', 'sensor_reading', 'irrigation_cycle_update']
        .forEach((t) => es.addEventListener(t, onPush));
    }

    // Polling: fast when SSE is down, a slow heartbeat when it is up, none
    // while the page is hidden. A tick is skipped while the previous refresh
    // is still in flight.
    const pollDue = () => !inflightRef.current
      && pollWait({ policy, sseUp, hidden: isHidden(), sinceLast: Date.now() - lastRefresh }) === 0;
    const id = setInterval(() => { if (pollDue()) kick(); }, POLL_TICK_MS);

    // Shown again after being hidden: refresh at once if one is due.
    const onVisible = () => { if (pollDue()) kick(); };
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onVisible);

    // The clock advances even when every fetch is hanging.
    const clockId = setInterval(() => {
      setState((s) => {
        const now = fmtClock();
        return s.clock === now ? s : { ...s, clock: now };
      });
    }, CLOCK_MS);

    return () => {
      clearInterval(id);
      clearInterval(clockId);
      if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisible);
      clearTimeout(debounce);
      clearTimeout(toastTimer.current);
      if (es) es.close();
    };
  }, [refresh]);

  // ---- actions (UnitActions above) ----
  //
  // The display number `n` never reaches the API; callers wait on an action
  // without a try/catch and never see an unhandled rejection.
  const actions = React.useMemo(() => {
    const run = (label, p) => p
      .then(() => refresh())
      .then(() => true)
      .catch((e) => { toast(`${label}: ${e.message}`); return false; });
    const shelfRun = (label, call) => (zoneKey) => (zoneKey ? run(label, call(zoneKey, surface)) : Promise.resolve(false));
    // mode: 'on' | 'off' | 'auto'. On and Off lapse back to the schedule
    // after MANUAL_OVERRIDE_MIN unless opts.expiresMinutes says otherwise
    // (0 holds until cleared); Auto clears any override.
    const expiry = (opts) => (opts && opts.expiresMinutes != null ? opts.expiresMinutes : MANUAL_OVERRIDE_MIN);
    const sensorKeyFor = (zoneKey) => {
      const s = shelvesRef.current.find((x) => x.zoneKey === zoneKey);
      return (s && s.sensorKey) || `soil_${zoneKey}_moisture`;
    };

    return {
      water: shelfRun('Water', api.runZone),
      drain: shelfRun('Drain', api.drainZone),
      purge: shelfRun('Purge', api.purgeZone),
      stop: shelfRun('Stop', api.stopZone),
      lights: (mode, opts) => run('Lights', api.lightingSet(mode, surface, expiry(opts))),
      fans: (mode, opts) => run('Fans', api.fansSet(mode, surface, expiry(opts))),
      // Watering automation master switch (settings key "automation"); the
      // backend keeps the stored watering window when only enabled is sent.
      setAutomation: (enabled) => run('Automation', api.updateSettings({ automation: { enabled } })),
      emergencyStop: () => run('E-stop', api.emergencyStop(surface)),
      shutdown: () => run('Shut down', api.shutdown(surface)),
      safetyReset: () => run('Reset safety', api.safetyReset(surface)),
      // Clear one latched lockout without resetting the rest (Steward).
      // Lockouts that track a live condition refuse with 409.
      clearLockout: (key) => run('Clear lockout', api.clearLockout(key, surface)),
      // System-wide suspend of irrigation automation.
      setMaintenance: (active) => run('Maintenance', api.setMaintenance(active)),
      // Pause or resume a shelf's sensors and valve without touching its
      // assignment.
      setShelfEnabled: (zoneKey, enabled) => run(enabled ? 'Enable' : 'Disable', api.updateZone(zoneKey, { enabled })),
      // Clearing a shelf's assignment also disables it (sensors and valve).
      unassign: (zoneKey) => run('Clear bay', api.updateZone(zoneKey, { species_list: [], enabled: false })),
      // Assign or edit a shelf: the zone settings, then its moisture rule.
      // `fields` are the assign modal's fields (common/shelfSettings.js),
      // plus three the v2 shelf page sends: `enabled` (a paused shelf stays
      // paused when only its settings change), `ruleEnabled` (the shelf's
      // own automatic-watering switch), `offlineBehavior`, and `noDailyCap`
      // (store no daily cap rather than keep the stored one).
      assign: async (zoneKey, fields) => {
        const d = (k) => (fields[k] != null ? fields[k] : ASSIGN_DEFAULTS[k]);
        try {
          await api.updateZone(zoneKey, {
            species_list: fields.speciesList,
            enabled: fields.enabled != null ? !!fields.enabled : true,
            drain_seconds: d('drainMin') * 60,
            purge_delay_seconds: d('purgeAfterMin') * 60,
            purge_seconds: d('purgeSec'),
            // Monitoring-only EC and temperature bands and the applied
            // profile. 0 clears a bound, so an unset range removes an old band.
            ec_min: fields.ecLo ?? 0,
            ec_max: fields.ecHi ?? 0,
            temp_min_f: fields.tempLo ?? 0,
            temp_max_f: fields.tempHi ?? 0,
            species_id: fields.speciesId || '',
            profile_id: fields.profileId || 0,
            profile_name: fields.profileName || '',
            stage: fields.stage || '',
          });
        } catch (e) {
          toast(`Assign: ${e.message}`);
          return false;
        }
        // Moisture band and soak time become the zone's moisture rule,
        // merged into the stored rule. A zone with no rule answers
        // {configured:false}. A failed read skips the write, so a rule that
        // could not be read is never saved over with defaults; the
        // assignment stands either way.
        let ruleSaved = true;
        try {
          const existing = await api.moistureControl(zoneKey);
          const rule = existing && existing.trigger_below != null ? existing : null;
          await api.updateMoistureControl(zoneKey, {
            enabled: fields.ruleEnabled != null ? !!fields.ruleEnabled : (rule ? rule.enabled : true),
            sensor_key: (rule && rule.sensor_key) || sensorKeyFor(zoneKey),
            trigger_below: fields.lo,
            recovered_above: fields.hi,
            run_duration_seconds: (fields.durMin || ASSIGN_DEFAULTS.durMin) * 60,
            // A field left out keeps the stored rule's value.
            minimum_interval_minutes: fields.minIntervalMin ?? ((rule && rule.minimum_interval_minutes) || ASSIGN_DEFAULTS.minIntervalMin),
            // noDailyCap (v2 shelf page) stores no cap at all.
            max_cycles_per_day: fields.noDailyCap ? null
              : (fields.maxCycles ?? ((rule && rule.max_cycles_per_day) || ASSIGN_DEFAULTS.maxCycles)),
            sensor_offline_behavior: fields.offlineBehavior || (rule && rule.sensor_offline_behavior) || 'lockout',
          });
        } catch (e) {
          ruleSaved = false;
          toast(`Moisture rule: ${e.message}`);
        }
        // Rules are cached; this flag survives a refresh that is already
        // in flight, so the next one reloads them.
        rulesDirtyRef.current = true;
        await refresh();
        return ruleSaved ? true : 'partial';
      },
      // Rack-wide settings for the Controls tab. These reject.
      loadRack: loadRackSettings,
      applyRack: async (changes) => { await saveRackSettings(changes); await refresh(); },
      dismissToast,
      toast: (message) => toast(message),
      refresh,
    };
  }, [surface, refresh, toast, dismissToast]);

  return [state, actions];
}
