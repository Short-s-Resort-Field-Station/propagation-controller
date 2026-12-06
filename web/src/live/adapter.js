// Maps propagationd API responses onto the shapes the surfaces draw. The UI is
// a pure function of what this builds. The stored settings are read in
// storedSettings.js; the control center works out its alerts in v2/alerts.js.
import { fmtClock, fmtDate, fmtStamp } from '../common/time.js';
import { SHELF, RACK } from '../common/status.js';

// Relay channels (software numbering, 1-indexed). The fans are the ganged
// circulation circuit (Numato silkscreen 3); keep in sync with
// devices.FansChannel. The pump relay (silkscreen 6) is read back for the
// list face's pump light.
export const PUMP_RELAY = 7;
export const FANS_RELAY = 4;

// The reservoir lockout level the daemon uses when none is stored. The API
// reads it back as safety.reservoir.min_level on /safety/status and stores it
// as settings.safety.min_reservoir_level; the UI calls it reservoirCutoff.
export const RESERVOIR_CUTOFF_DEFAULT = 20;

const CAT_STRIPE = {
  canopy: 'var(--sage-deep)', nurse: 'var(--ochre)', riparian: 'var(--river)', wildflower: 'var(--ochre)', wetland: 'var(--river)',
  wildlife: 'var(--ochre)', specialty: 'var(--oxblood)', shrub: 'var(--sage)',
  vine: 'var(--sage)', grass: 'var(--river)',
};

export const cToF = (c) => Math.round(c * 9 / 5 + 32);

const EVENT_SEV = {
  error: 'var(--oxblood)',
  warning: 'var(--ochre)',
  info: 'var(--sage)',
};

function eventColor(e) {
  if (e.level !== 'info') return EVENT_SEV[e.level] || 'var(--sage)';
  if (/irrigation|moisture|water/.test(e.event_type)) return 'var(--river)';
  if (/lighting/.test(e.event_type)) return 'var(--ochre)';
  return 'var(--sage)';
}

// zone_key "zone_7" → "07"; falls back to list position only when the key
// carries no number.
export function shelfNumber(zoneKey, index = 0) {
  const m = /zone_(\d+)/.exec(zoneKey || '');
  return String(m ? Number(m[1]) : index + 1).padStart(2, '0');
}

// A shelf's temperature and EC keys are siblings of its moisture key
// (soil_zone_2_moisture → soil_zone_2_temperature), never the array index.
export function siblingKey(sensorKey, name) {
  if (!sensorKey) return null;
  return sensorKey.replace(/_moisture$/, '_' + name);
}

const ALARM_STATUSES = new Set([SHELF.SENSOR_FAULT, SHELF.DRY, SHELF.MONITORING]);

/**
 * One shelf as every surface draws it. Lighting and fans are rack-wide and
 * live on the hook state, never on a shelf.
 *
 * @typedef {Object} Shelf
 * @property {string} n            display number, zero-padded ('07'); display only
 * @property {string} zoneKey      the API's zone key; every action takes this
 * @property {?string} sensorKey   the moisture probe's key, or null
 * @property {boolean} active      the zone is enabled
 * @property {boolean} assigned    a species is recorded (a disabled, assigned shelf is paused)
 * @property {?{state:string, duration:number}} cycle  the live cycle phase, or null when idle
 * @property {?{pos:number, kind:string, behind:?string}} queued  queue place, or null
 * @property {?{at:string, seconds:number}} purgeDue  an armed post-drain purge, or null
 * @property {boolean} hasRule     a moisture rule exists (without one there is no target band)
 * @property {string} species      first two common names, joined with ' + '
 * @property {string} tag          first two Latin names, upper case
 * @property {string} latin        first two Latin names as written, joined with ' · '
 * @property {{name:string, latin:string}[]} speciesList  every species on the shelf
 * @property {{name:string, latin:string}[]} speciesMore  the species after the first two
 * @property {?number[]} ecBand    [min, max] µS/cm, or null
 * @property {?number[]} tempBand  [min, max] °F, or null
 * @property {string} speciesId
 * @property {number} profileId
 * @property {string} profileName
 * @property {string} stage
 * @property {Object} raw          stored settings for the edit modal (minutes, bands, guards)
 * @property {boolean} probe       the probe is reporting (fresh), whatever the value
 * @property {number} moisture     %VWC, 0 when disabled or unread
 * @property {number} temp         °F, 0 when unread
 * @property {?number} ec          µS/cm, or null
 * @property {number} lo           moisture band low (40 without a rule)
 * @property {number} hi           moisture band high (70 without a rule)
 * @property {string} lastWater    'HH:MM' of the last pump run, or '—'
 * @property {string} lastWaterDate 'MM/DD/YY' of the last pump run, or ''
 * @property {string} usage        last pump run length, '4.5 min' or '—'
 * @property {string} status       one of SHELF in common/status.js
 * @property {string} stripe       category colour
 */

/** @returns {Shelf[]} */
export function buildShelves({ zonesResp, sensorsResp, rules, maintenance }) {
  const engine = zonesResp.engine || {};
  const activeZone = engine.active_cycle ? engine.active_cycle.zone_key : null;
  // The active cycle's fine-grained phase, so the fill (pump on) and the
  // drain-back (pump off, valve open) read distinctly.
  const activeState = engine.active_cycle ? engine.active_cycle.state : null;
  const queuedZones = new Set((engine.queue || []).map((q) => q.zone_key));
  // A shelf waiting behind another's cycle shows as Queued, with a Cancel on
  // its detail screen, so a request queued by accident can be taken back.
  const queueInfo = {};
  (engine.queue || []).forEach((q, idx) => {
    queueInfo[q.zone_key] = {
      pos: idx + 1 + (engine.active_cycle ? 1 : 0),
      kind: q.drain_only ? (q.trigger_source === 'purge' ? 'Purge' : 'Drain') : 'Water',
      behind: idx === 0 ? (engine.active_cycle ? engine.active_cycle.zone_key : null) : (engine.queue[idx - 1].zone_key),
    };
  });
  // Post-drain purges the engine has armed (valve re-open, pump off), shown
  // so nobody purges by hand a shelf that is about to purge itself.
  const purgeDueByZone = {};
  for (const p of engine.pending_purges || []) purgeDueByZone[p.zone_key] = { at: p.due_at, seconds: p.seconds };

  // Per-shelf root-zone temperature (°F) and substrate EC (µS/cm), keyed by
  // sensor key: every shelf has its own probe.
  const tempFByKey = {};
  const ecByKey = {};
  for (const dev of sensorsResp.sensors || []) {
    for (const m of dev.measurements || []) {
      if (m.name === 'temperature' && m.value != null) tempFByKey[m.sensor_key] = cToF(m.value);
      if (m.name === 'ec' && m.value != null) ecByKey[m.sensor_key] = Math.round(m.value);
    }
  }

  // The active cycle's real phase and duration, for the kiosk label.
  const cycle = engine.active_cycle
    ? { state: engine.active_cycle.state, duration: engine.active_cycle.duration_seconds || 0 }
    : null;

  return (zonesResp.zones || []).map((z, i) => {
    // Shelf number and probe keys come from the zone itself, not the array
    // index: zones may be deleted or renamed.
    const n = shelfNumber(z.zone_key, i);
    const sensorKey = z.soil_sensor_key || null;
    const cfg = z.config || {};
    const rule = rules[z.zone_key];
    const lo = rule ? Math.round(rule.trigger_below) : 0;
    const hi = rule ? Math.round(rule.recovered_above ?? Math.min(rule.trigger_below + 10, 95)) : 0;
    const moisture = z.latest ? Math.round(z.latest.moisture) : 0;
    const sensorFresh = z.latest && Date.now() - new Date(z.latest.read_at).getTime() < 5 * 60e3;

    // A shelf with a specimen assigned but disabled is paused (a manual
    // override, or its assignment is mid-change), distinct from a vacant bay.
    const assigned = Array.isArray(cfg.species_list) && cfg.species_list.some((x) => x && x.name);

    // Moisture judgments (Dry, Monitoring) apply only when the shelf has a
    // probe reporting: a probe-less shelf is unmetered, not dry.
    let status = SHELF.HEALTHY;
    if (!z.enabled) status = assigned ? SHELF.DISABLED : SHELF.INACTIVE;
    else if (z.zone_key === activeZone) status = activeState === 'draining' ? SHELF.DRAINING : SHELF.WATERING;
    else if (z.soil_sensor_key && !sensorFresh) status = SHELF.SENSOR_FAULT;
    else if (rule && z.soil_sensor_key && sensorFresh && moisture < lo) status = SHELF.DRY;
    else if (rule && z.soil_sensor_key && sensorFresh && moisture < lo + 3) status = SHELF.MONITORING;
    else if (queuedZones.has(z.zone_key)) status = SHELF.QUEUED;

    // In maintenance mode the per-shelf moisture and probe alarms are calmed
    // (pulling probes or moving trays must not raise Sensor Fault, Dry or
    // Monitoring). The readings still display; only the alarm is suppressed.
    if (maintenance && ALARM_STATUSES.has(status)) status = SHELF.MAINTENANCE;

    // "Last Water" is the last cycle that ran the pump. last_cycle may be a
    // drain, a purge or a refused attempt, which would read "0 min" or "—".
    const last = z.last_watering || null;
    // A shelf lists any number of species. species/tag/latin show the first
    // two (the touch panel has room for only those); the website and phone
    // show the rest behind "+ N others".
    const speciesList = (Array.isArray(cfg.species_list) ? cfg.species_list : [])
      .filter((x) => x && x.name).map((x) => ({ name: x.name, latin: x.latin || '' }));
    const [first, second] = speciesList;
    const species1 = first ? first.name : (z.enabled ? z.name : 'Unassigned');
    const species = second ? `${species1} + ${second.name}` : species1;
    const tag1 = ((first && first.latin) || (z.enabled ? '' : 'EMPTY BAY')).toUpperCase();
    const tag = second && second.latin ? `${tag1} · ${second.latin.toUpperCase()}` : tag1;
    // Latin names as written (the UIs italicise them after the common name).
    const latin = [first && first.latin, second && second.latin].filter(Boolean).join(' · ');
    const cat = (cfg.species_category || '').toLowerCase();

    return {
      n,
      zoneKey: z.zone_key,
      sensorKey,
      active: z.enabled,
      cycle: z.zone_key === activeZone ? cycle : null,
      queued: queueInfo[z.zone_key] ? {
        ...queueInfo[z.zone_key],
        behind: queueInfo[z.zone_key].behind ? shelfNumber(queueInfo[z.zone_key].behind, -1) : null,
      } : null,
      purgeDue: purgeDueByZone[z.zone_key] || null,
      hasRule: !!rule,
      assigned,
      species,
      tag,
      latin,
      // Monitoring-only EC and temperature bands, and the applied profile.
      ecBand: (cfg.ec_min != null && cfg.ec_max != null) ? [cfg.ec_min, cfg.ec_max] : null,
      tempBand: (cfg.temp_min_f != null && cfg.temp_max_f != null) ? [cfg.temp_min_f, cfg.temp_max_f] : null,
      speciesId: cfg.species_id || '',
      profileId: cfg.profile_id || 0,
      profileName: cfg.profile_name || '',
      stage: cfg.stage || '',
      speciesList,
      speciesMore: speciesList.slice(2),
      // Stored settings for the edit modal (the display strings above are joined).
      raw: {
        speciesList,
        durMin: rule ? Math.max(1, Math.round(rule.run_duration_seconds / 60)) : 0,
        // Drain-back time (valve holds open after the pump stops), minutes.
        drainMin: Math.max(0, Math.round((cfg.drain_seconds ?? 300) / 60)),
        // Post-drain purge: minutes after the drain, seconds open.
        purgeAfterMin: Math.max(0, Math.round((cfg.purge_delay_seconds ?? 0) / 60)),
        purgeSec: Math.max(0, Math.round(cfg.purge_seconds ?? 0)),
        ecLo: cfg.ec_min ?? null, ecHi: cfg.ec_max ?? null,
        tempLo: cfg.temp_min_f ?? null, tempHi: cfg.temp_max_f ?? null,
        speciesId: cfg.species_id || '', profileId: cfg.profile_id || 0, stage: cfg.stage || '',
        // Moisture guards, so a shelf round-trips into a saved profile.
        minIntervalMin: rule ? rule.minimum_interval_minutes : null,
        maxCycles: rule ? (rule.max_cycles_per_day ?? null) : null,
        // The rule's own switch and what it does when the probe goes quiet
        // (the v2 shelf page); null when the shelf has no rule yet.
        ruleEnabled: rule ? rule.enabled !== false : null,
        offlineBehavior: rule ? (rule.sensor_offline_behavior || 'lockout') : null,
      },
      // A probe is present when its sensor is reporting, whatever the value:
      // a probe in air legitimately reads 0.0 %VWC.
      probe: !!(z.enabled && z.soil_sensor_key && sensorFresh),
      moisture: z.enabled ? moisture : 0,
      temp: z.enabled ? (tempFByKey[siblingKey(sensorKey, 'temperature')] ?? 0) : 0,
      ec: z.enabled ? (ecByKey[siblingKey(sensorKey, 'ec')] ?? null) : null,
      lo: lo || 40,
      hi: hi || 70,
      lastWater: last ? fmtClock(last.started_at) || '—' : '—',
      lastWaterDate: last ? fmtDate(last.started_at) : '',
      usage: last && last.actual_duration_seconds != null
        ? `${Math.round((last.actual_duration_seconds / 60) * 10) / 10} min`
        : '—',
      status,
      stripe: CAT_STRIPE[cat] || 'var(--river)',
    };
  });
}

// An active manual override on the lighting or fan scheduler, or null.
function buildOverride(o) {
  return o
    ? { mode: o.mode, until: o.until || null, actor: o.actor || '', since: o.since || null }
    : null;
}

/**
 * Rack-wide lights and fans: one relay each, one schedule each, at most one
 * manual override each, and the pump relay as the board reads it back. Fans
 * read /fans/status when the daemon has it and fall back to the relay
 * readback.
 *
 * @typedef {Object} Override
 * @property {'on'|'off'} mode
 * @property {?string} until   when it lapses back to the schedule, or null (held)
 * @property {string} actor
 * @property {?string} since
 *
 * @typedef {Object} Rack
 * @property {boolean} lightOn
 * @property {?Override} lightOverride
 * @property {{on:string, off:string}} lightSchedule  'HH:MM' or '—'
 * @property {boolean} fanOn
 * @property {?Override} fanOverride
 * @property {boolean} pumpOn
 *
 * @returns {Rack}
 */
export function buildRackLighting({ lighting, fans, relays }) {
  const sch = (lighting && lighting.schedule) || {};
  const relayOn = (ch) => ((relays && relays.relays) || []).some((r) => r.channel === ch && r.state === 'on');
  return {
    lightOn: !!lighting && lighting.relay_state === 'on',
    lightOverride: buildOverride(lighting && lighting.override),
    lightSchedule: { on: sch.on_time || '—', off: sch.off_time || '—' },
    fanOn: fans ? fans.relay_state === 'on' : relayOn(FANS_RELAY),
    fanOverride: buildOverride(fans && fans.override),
    pumpOn: relayOn(PUMP_RELAY),
  };
}

export function buildRackStatus({ health, safety, zonesResp, maintenance }) {
  if (safety.emergency_stop && safety.emergency_stop.active) return RACK.FAULT;
  if (health.status !== 'ok') return RACK.FAULT;
  if (zonesResp.engine && zonesResp.engine.active_cycle) {
    // A cycle in progress (a manual water during maintenance, say) still
    // reads Watering or Draining; the maintenance banner shows the mode.
    return zonesResp.engine.active_cycle.state === 'draining' ? RACK.DRAINING : RACK.WATERING;
  }
  // A safety lockout means Water Now is guaranteed to be refused: say so in
  // the header instead of "Operational".
  if (buildLockouts(safety).length) return RACK.LOCKED_OUT;
  // Maintenance shows unless a fault or an active cycle takes precedence.
  if (maintenance) return RACK.MAINTENANCE;
  return RACK.OPERATIONAL;
}

// Active safety lockout keys (e.g. "pump_max_runtime", "reservoir_low").
export function buildLockouts(safety) {
  return ((safety && safety.lockouts) || []).map((l) => l.key || String(l)).filter(Boolean);
}

// Lockouts latched until a person resets them (automatic ones clear
// themselves).
export function buildLatched(safety) {
  return ((safety && safety.lockouts) || []).filter((l) => l && l.auto === false).map((l) => l.key);
}

// The reservoir cutoff as the safety supervisor reports it. 0 is a real
// value (the daemon allows it); only a missing one falls back to the default.
export function buildReservoirCutoff(safety) {
  const v = safety && safety.reservoir ? safety.reservoir.min_level : null;
  return v ?? RESERVOIR_CUTOFF_DEFAULT;
}

// The person who asked for a control action: the "user" detail (a username,
// or "Rack Console" for the kiosk). '' when nobody asked or the reader is not
// signed in. /events sends the details as a JSON string, the stream as an
// object.
export function eventUser(e) {
  let d = e.details || null;
  if (!d && e.details_json) {
    try { d = JSON.parse(e.details_json); } catch { d = null; }
  }
  return d && typeof d.user === 'string' ? d.user : '';
}

export function buildLog(eventsResp) {
  return (eventsResp.events || []).map((e) => {
    const user = eventUser(e);
    return {
      ts: fmtStamp(e.occurred_at),
      ev: e.message,
      em: (e.event_type || '').replace(/_/g, ' ').toUpperCase() + (e.actor ? ' · ' + e.actor.toUpperCase() : '')
        + (user ? ' · BY ' + user.toUpperCase() : ''),
      sev: eventColor(e),
    };
  });
}

// The reservoir percentage is trusted only while its level measurement is
// fresh (under 5 minutes). A stale or absent probe reports online:false, so
// the surfaces draw "— %" and "sensor offline" instead of a confident number.
export const RESERVOIR_STALE_MS = 5 * 60e3;
export function buildReservoir(sensorsResp, now = Date.now()) {
  for (const dev of (sensorsResp && sensorsResp.sensors) || []) {
    if (dev.type !== 'reservoir_sensor') continue;
    for (const m of dev.measurements || []) {
      if (m.name !== 'level') continue;
      const readAt = m.read_at ? new Date(m.read_at).getTime() : NaN;
      const fresh = m.value != null && Number.isFinite(readAt) && now - readAt < RESERVOIR_STALE_MS;
      return {
        pct: fresh ? Math.max(0, Math.min(100, Math.round(m.value))) : 0,
        online: fresh,
      };
    }
  }
  return { pct: 0, online: false };
}

// The backend species register in the shape the assign modal and the batch
// form read.
export function buildSpeciesCatalog(speciesResp) {
  // Latin name, category and method may be empty in the register.
  return (speciesResp.species || []).map((s) => {
    const latin = s.latin_name || '';
    const cat = s.category || '';
    return {
      // The botanical ID, which species profiles key off.
      id: s.id,
      species: s.common_name,
      tag: latin.toUpperCase(),
      latin,
      hab: [cat.charAt(0).toUpperCase() + cat.slice(1), s.method || '', s.difficulty ? 'difficulty ' + s.difficulty + '/5' : '']
        .filter(Boolean).join(' · '),
      category: cat,
      lo: 40, hi: 70,
      // Default monitoring bands until a profile or manual entry overrides
      // them. EC in µS/cm: cuttings and seedlings generally want a low-salts
      // substrate (about 500–1500).
      ecLo: 500, ecHi: 1500, tempLo: 68, tempHi: 78,
      stripe: CAT_STRIPE[cat] || 'var(--sage)',
    };
  });
}
