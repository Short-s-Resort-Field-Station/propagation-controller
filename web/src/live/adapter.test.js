// Adapter tests: the UI is a pure function of what these builders return, so
// the rules about what the screens may claim are pinned here.
import { describe, it, expect } from 'vitest';
import {
  buildShelves, buildReservoir, buildRackStatus, buildLockouts,
  buildRackLighting, shelfNumber, siblingKey,
  buildSpeciesCatalog, buildReservoirCutoff, RESERVOIR_CUTOFF_DEFAULT, buildLog,
} from './adapter.js';
import { buildAlerts, pruneAcks } from './alerts.js';
import { buildMaintenance, buildStoredReservoirCutoff } from './storedSettings.js';
import { SHELF } from '../common/status.js';

const NOW = Date.now();
const iso = (agoMs) => new Date(NOW - agoMs).toISOString();

function zone(over = {}) {
  return {
    zone_key: 'zone_2', name: 'Shelf 2', enabled: true, soil_sensor_key: 'soil_zone_2_moisture',
    config: { species_list: [{ name: 'Bald Cypress', latin: 'Taxodium distichum' }], species_category: 'riparian' },
    latest: { moisture: 0.0, read_at: iso(10e3) },
    ...over,
  };
}

function inputs({ zones = [zone()], engine = {}, sensors = [], rules = {}, maintenance = false, lighting = {}, relays = [] } = {}) {
  return {
    zonesResp: { zones, engine },
    sensorsResp: { sensors },
    lighting: { relay_state: 'off', schedule: { on_time: '06:00', off_time: '19:00' }, ...lighting },
    relays: { relays },
    rules,
    maintenance,
  };
}

describe('shelf keys', () => {
  it('derives the shelf number from zone_key, not the array index', () => {
    expect(shelfNumber('zone_7', 0)).toBe('07');
    expect(shelfNumber('zone_12', 0)).toBe('12');
    expect(shelfNumber('bench', 2)).toBe('03');
  });
  it('derives temperature/EC keys from the moisture key', () => {
    expect(siblingKey('soil_zone_2_moisture', 'temperature')).toBe('soil_zone_2_temperature');
    expect(siblingKey('soil_zone_2_moisture', 'ec')).toBe('soil_zone_2_ec');
    expect(siblingKey(null, 'ec')).toBeNull();
  });
  it('maps temperature and EC to the shelf by its own sensor key', () => {
    const sensors = [{ type: 'soil_sensor', measurements: [
      { sensor_key: 'soil_zone_2_temperature', name: 'temperature', value: 20, read_at: iso(1e3) },
      { sensor_key: 'soil_zone_2_ec', name: 'ec', value: 1131.4, read_at: iso(1e3) },
      { sensor_key: 'soil_zone_1_temperature', name: 'temperature', value: 0, read_at: iso(1e3) },
    ] }];
    const [s] = buildShelves(inputs({ sensors }));
    expect(s.n).toBe('02');
    expect(s.zoneKey).toBe('zone_2');
    expect(s.sensorKey).toBe('soil_zone_2_moisture');
    expect(s.temp).toBe(68);
    expect(s.ec).toBe(1131);
  });
});

describe('buildShelves status', () => {
  it('a fresh probe reading 0.0 %VWC is a reading, not a fault', () => {
    const [s] = buildShelves(inputs());
    expect(s.probe).toBe(true);
    expect(s.moisture).toBe(0);
    expect(s.status).toBe('Healthy');
  });
  it('a stale probe is a Sensor Fault', () => {
    const [s] = buildShelves(inputs({ zones: [zone({ latest: { moisture: 44, read_at: iso(6 * 60e3) } })] }));
    expect(s.probe).toBe(false);
    expect(s.status).toBe('Sensor Fault');
  });
  it('Draining comes from the engine phase, with the cycle exposed', () => {
    const engine = { active_cycle: { zone_key: 'zone_2', state: 'draining', duration_seconds: 300 }, queue: [] };
    const [s] = buildShelves(inputs({ engine }));
    expect(s.status).toBe('Draining');
    expect(s.cycle).toEqual({ state: 'draining', duration: 300 });
  });
  it('Watering while flooding, idle shelves carry no cycle', () => {
    const engine = { active_cycle: { zone_key: 'zone_2', state: 'flooding', duration_seconds: 60 }, queue: [] };
    const [a, b] = buildShelves(inputs({ engine, zones: [zone(), zone({ zone_key: 'zone_3', soil_sensor_key: 'soil_zone_3_moisture' })] }));
    expect(a.status).toBe('Watering');
    expect(a.cycle.state).toBe('flooding');
    expect(b.status).toBe('Healthy');
    expect(b.cycle).toBeNull();
  });
  it('Disabled (assigned, paused) vs Inactive (vacant bay)', () => {
    const [dis, vac] = buildShelves(inputs({ zones: [
      zone({ enabled: false }),
      zone({ zone_key: 'zone_3', enabled: false, config: {} }),
    ] }));
    expect(dis.status).toBe('Disabled');
    expect(dis.assigned).toBe(true);
    expect(vac.status).toBe('Inactive');
    expect(vac.assigned).toBe(false);
  });
  it('flags a missing moisture rule so the UI says "Target · not set"', () => {
    const [noRule] = buildShelves(inputs());
    expect(noRule.hasRule).toBe(false);
    const [withRule] = buildShelves(inputs({ rules: { zone_2: { trigger_below: 55, recovered_above: 70 } } }));
    expect(withRule.hasRule).toBe(true);
    expect(withRule.lo).toBe(55);
    expect(withRule.hi).toBe(70);
  });
  it('keeps rack-wide lights and fans off the shelves', () => {
    const [s] = buildShelves(inputs());
    for (const k of ['light', 'lightOverride', 'fan', 'on', 'off']) expect(s).not.toHaveProperty(k);
  });
});

describe('buildRackStatus / lockouts', () => {
  const health = { status: 'ok' };
  it('is Locked Out when the safety supervisor holds a lockout', () => {
    const safety = { emergency_stop: { active: false }, lockouts: [{ key: 'pump_max_runtime', reason: 'x' }] };
    expect(buildRackStatus({ health, safety, zonesResp: { engine: {} }, maintenance: false })).toBe('Locked Out');
    expect(buildLockouts(safety)).toEqual(['pump_max_runtime']);
  });
  it('precedence: estop > active cycle > lockout > maintenance', () => {
    const lock = { emergency_stop: { active: false }, lockouts: [{ key: 'reservoir_low' }] };
    expect(buildRackStatus({ health, safety: { ...lock, emergency_stop: { active: true } }, zonesResp: { engine: {} }, maintenance: true })).toBe('Fault');
    expect(buildRackStatus({ health, safety: lock, zonesResp: { engine: { active_cycle: { state: 'flooding' } } }, maintenance: true })).toBe('Watering');
    expect(buildRackStatus({ health, safety: lock, zonesResp: { engine: {} }, maintenance: true })).toBe('Locked Out');
    expect(buildRackStatus({ health, safety: { emergency_stop: { active: false }, lockouts: [] }, zonesResp: { engine: {} }, maintenance: true })).toBe('Maintenance');
    expect(buildRackStatus({ health, safety: { emergency_stop: { active: false }, lockouts: [] }, zonesResp: { engine: {} }, maintenance: false })).toBe('Operational');
  });
});

describe('buildReservoir', () => {
  const resv = (m) => ({ sensors: [{ type: 'reservoir_sensor', measurements: m }] });
  it('reads a fresh level measurement', () => {
    const r = buildReservoir(resv([
      { sensor_key: 'reservoir_level_temperature', name: 'temperature', value: 21, read_at: iso(5e3) },
      { sensor_key: 'reservoir_level_level', name: 'level', value: 52.4, read_at: iso(5e3) },
    ]), NOW);
    expect(r).toEqual({ pct: 52, online: true });
  });
  it('a stale level reading is offline', () => {
    const r = buildReservoir(resv([{ name: 'level', value: 52, read_at: iso(6 * 60e3) }]), NOW);
    expect(r.online).toBe(false);
    expect(r.pct).toBe(0);
  });
  it('no read_at, null value, or no reservoir device → offline', () => {
    expect(buildReservoir(resv([{ name: 'level', value: 52 }]), NOW).online).toBe(false);
    expect(buildReservoir(resv([{ name: 'level', value: null, read_at: iso(1e3) }]), NOW).online).toBe(false);
    expect(buildReservoir({ sensors: [] }, NOW)).toEqual({ pct: 0, online: false });
    expect(buildReservoir({}, NOW).online).toBe(false);
  });
  it('ignores non-level measurements on the device', () => {
    expect(buildReservoir(resv([{ name: 'temperature', value: 99, read_at: iso(1e3) }]), NOW).online).toBe(false);
  });
});

describe('buildMaintenance', () => {
  it('reads the parsed or stringified switch', () => {
    expect(buildMaintenance({ settings: { maintenance: { active: true } } })).toBe(true);
    expect(buildMaintenance({ settings: { maintenance: '{"active":true}' } })).toBe(true);
    expect(buildMaintenance({ settings: { maintenance: { active: false } } })).toBe(false);
  });
  it('tolerates absence and garbage', () => {
    expect(buildMaintenance({ settings: {} })).toBe(false);
    expect(buildMaintenance({})).toBe(false);
    expect(buildMaintenance(null)).toBe(false);
    expect(buildMaintenance({ settings: { maintenance: '{nope' } })).toBe(false);
  });
});

describe('queue + purge', () => {
  it('a shelf waiting in the engine queue reads Queued, with kind and who it waits behind', () => {
    const engine = {
      active_cycle: { zone_key: 'zone_1', state: 'flooding', duration_seconds: 60 },
      queue: [
        { zone_key: 'zone_2', drain_only: true, trigger_source: 'drain' },
        { zone_key: 'zone_3', duration_seconds: 60 },
      ],
      pending_purges: [],
    };
    const zones = [zone({ zone_key: 'zone_1', name: 'Shelf 1' }), zone(), zone({ zone_key: 'zone_3', name: 'Shelf 3' })];
    const [s1, s2, s3] = buildShelves(inputs({ zones, engine }));
    expect(s1.status).toBe('Watering');
    expect(s1.queued).toBeNull();
    expect(s2.status).toBe('Queued');
    expect(s2.queued).toEqual({ pos: 2, kind: 'Drain', behind: '01' });
    expect(s3.status).toBe('Queued');
    expect(s3.queued).toEqual({ pos: 3, kind: 'Water', behind: '02' });
  });
  it('a queued shelf with nothing running has no "behind" and keeps Queued under maintenance', () => {
    const engine = { active_cycle: null, queue: [{ zone_key: 'zone_2', drain_only: true, trigger_source: 'purge' }] };
    const [s] = buildShelves(inputs({ engine, maintenance: true }));
    expect(s.status).toBe('Queued');
    expect(s.queued).toEqual({ pos: 1, kind: 'Purge', behind: null });
  });
  it('surfaces an armed post-drain purge on its shelf only', () => {
    const due = iso(-30 * 60e3);
    const engine = { active_cycle: null, queue: [], pending_purges: [{ zone_key: 'zone_2', due_at: due, seconds: 60 }] };
    const zones = [zone(), zone({ zone_key: 'zone_3', name: 'Shelf 3' })];
    const [s2, s3] = buildShelves(inputs({ zones, engine }));
    expect(s2.purgeDue).toEqual({ at: due, seconds: 60 });
    expect(s3.purgeDue).toBeNull();
    expect(s2.status).toBe('Healthy');
  });
});

describe('buildShelves species list', () => {
  it('keeps the first two in species and the rest in speciesMore', () => {
    const zones = [zone({ config: {
      species_list: [{ name: 'Texas Mountain Laurel', latin: 'SOPHORA SECUNDIFLORA' }, { name: 'Chickasaw Plum', latin: 'PRUNUS ANGUSTIFOLIA' },
        { name: 'Agarita', latin: 'MAHONIA TRIFOLIOLATA' }] } })];
    const [s] = buildShelves(inputs({ zones }));
    expect(s.species).toBe('Texas Mountain Laurel + Chickasaw Plum');
    expect(s.speciesList.map((x) => x.name)).toEqual(['Texas Mountain Laurel', 'Chickasaw Plum', 'Agarita']);
    expect(s.speciesMore.map((x) => x.name)).toEqual(['Agarita']);
    expect(s.tag).toBe('SOPHORA SECUNDIFLORA · PRUNUS ANGUSTIFOLIA');
  });
  it('shows the shelf name for an enabled shelf with no species', () => {
    const [s] = buildShelves(inputs({ zones: [zone({ config: {} })] }));
    expect(s.species).toBe('Shelf 2');
    expect(s.speciesList).toEqual([]);
  });
});

describe('rack-wide lighting and fans', () => {
  it('surfaces the manual lighting override and the schedule', () => {
    const r = buildRackLighting({
      lighting: { relay_state: 'on', schedule: { on_time: '06:00', off_time: '19:00' }, override: { mode: 'on', until: iso(-3600e3), actor: 'manual_web' } },
      fans: null, relays: { relays: [] },
    });
    expect(r.lightOn).toBe(true);
    expect(r.lightOverride.mode).toBe('on');
    expect(r.lightSchedule).toEqual({ on: '06:00', off: '19:00' });
  });
  it('reads the fans from /fans/status, or the relay when it is missing', () => {
    const relays = { relays: [{ channel: 4, state: 'on' }, { channel: 7, state: 'on' }] };
    expect(buildRackLighting({ lighting: {}, fans: { relay_state: 'off' }, relays }).fanOn).toBe(false);
    const fallback = buildRackLighting({ lighting: {}, fans: null, relays });
    expect(fallback.fanOn).toBe(true);
    expect(fallback.pumpOn).toBe(true);
    expect(fallback.fanOverride).toBeNull();
  });
});

describe('buildAlerts', () => {
  const base = { shelves: [], reservoir: 50, reservoirOnline: true, reservoirCutoff: 20, clock: '10:00', rack: { lightOverride: null, fanOverride: null }, ready: true };
  it('raises a low reservoir only from a fresh reading', () => {
    expect(buildAlerts({ ...base, reservoir: 15 }).map((a) => a.id)).toEqual(['RES']);
    expect(buildAlerts({ ...base, reservoir: 0, reservoirOnline: false }).map((a) => a.id)).toEqual(['RESOFF']);
    expect(buildAlerts({ ...base, reservoirOnline: false, ready: false })).toEqual([]);
  });
  it('names shelf problems and forced relays', () => {
    const shelves = [{ n: '02', active: true, status: SHELF.DRY }, { n: '03', active: false, status: SHELF.DRY }];
    const out = buildAlerts({ ...base, shelves, rack: { lightOverride: null, fanOverride: { mode: 'on', actor: 'manual_touch', until: null, since: null } } });
    expect(out.map((a) => a.id)).toEqual(['D02', 'OVF']);
    expect(out[1].msg).toBe('Fans forced on from the rack panel. Stays that way until switched to Auto.');
  });
});

describe('buildSpeciesCatalog', () => {
  it('maps a species with empty optional fields instead of throwing', () => {
    const [sp] = buildSpeciesCatalog({ species: [{ id: 'X', common_name: 'Unknown', latin_name: null, category: null, method: null }] });
    expect(sp).toMatchObject({ id: 'X', species: 'Unknown', tag: '', latin: '', hab: '', category: '' });
  });
  it('says category, method and difficulty', () => {
    const [sp] = buildSpeciesCatalog({ species: [{ id: 'ILDE', common_name: 'Possumhaw', latin_name: 'Ilex decidua', category: 'shrub', method: 'cuttings', difficulty: 3 }] });
    expect(sp.hab).toBe('Shrub · cuttings · difficulty 3/5');
    expect(sp.tag).toBe('ILEX DECIDUA');
  });
});

describe('reservoir cutoff', () => {
  it('reads 0 as 0 from both the safety status and the stored settings', () => {
    expect(buildReservoirCutoff({ reservoir: { min_level: 0 } })).toBe(0);
    expect(buildStoredReservoirCutoff({ settings: { safety: { min_reservoir_level: 0 } } })).toBe(0);
  });
  it('falls back to the default only when the value is missing', () => {
    expect(buildReservoirCutoff({})).toBe(RESERVOIR_CUTOFF_DEFAULT);
    expect(buildStoredReservoirCutoff({ settings: {} })).toBe(RESERVOIR_CUTOFF_DEFAULT);
  });
});

describe('pruneAcks', () => {
  it('forgets an acknowledgement once its alert clears', () => {
    expect(pruneAcks({ D02: true, RES: true }, ['RES'])).toEqual({ RES: true });
  });
  it('returns the same object when nothing changed', () => {
    const acked = { D02: true };
    expect(pruneAcks(acked, ['D02', 'OVL'])).toBe(acked);
  });
});

describe('buildLog: who asked', () => {
  const ev = (over) => ({ occurred_at: '2026-11-30T14:32:00Z', message: 'Shelf 2 watered', event_type: 'manual_water', actor: 'manual_web', ...over });
  const em = (e) => buildLog({ events: [e] })[0].em;

  it('adds the person from details_json', () => {
    expect(em(ev({ details_json: '{"zone":"zone_2","user":"ana"}' }))).toBe('MANUAL WATER · MANUAL_WEB · BY ANA');
  });

  it('reads the stream form, where details is an object', () => {
    expect(em(ev({ details: { user: 'ana' } }))).toBe('MANUAL WATER · MANUAL_WEB · BY ANA');
  });

  it('names the kiosk as Rack Console', () => {
    expect(em(ev({ actor: 'manual_touch', details_json: '{"user":"Rack Console"}' }))).toBe('MANUAL WATER · MANUAL_TOUCH · BY RACK CONSOLE');
  });

  it('reads exactly as before without a person', () => {
    expect(em(ev({}))).toBe('MANUAL WATER · MANUAL_WEB');
    expect(em(ev({ details_json: '{"zone":"zone_2"}' }))).toBe('MANUAL WATER · MANUAL_WEB');
    expect(em(ev({ details_json: 'not json' }))).toBe('MANUAL WATER · MANUAL_WEB');
    expect(em(ev({ actor: null }))).toBe('MANUAL WATER');
  });
});
