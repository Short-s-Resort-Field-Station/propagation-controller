// Demo data for the design harness (preview.html). Nothing here talks to the
// rack: every call resolves locally. The shelves go through the real adapter
// (buildShelves) so the screens see the same shapes they get live.
import React from 'react';
import { buildShelves, buildSpeciesCatalog, buildLockouts, buildLatched, buildRackLighting } from '../live/adapter.js';

const ago = (min) => new Date(Date.now() - min * 60e3).toISOString();
const ok = (v) => new Promise((r) => setTimeout(() => r(v), 30));

const SPECIES = { species: [
  { id: 'TADI', common_name: 'Bald Cypress', latin_name: 'Taxodium distichum', category: 'canopy', method: 'Cuttings', difficulty: 2 },
  { id: 'DITE', common_name: 'Texas Persimmon', latin_name: 'Diospyros texana', category: 'shrub', method: 'Seed', difficulty: 3 },
  { id: 'CEOC', common_name: 'Buttonbush', latin_name: 'Cephalanthus occidentalis', category: 'wetland', method: 'Cuttings', difficulty: 1 },
  { id: 'CHLA', common_name: 'Inland Sea Oats', latin_name: 'Chasmanthium latifolium', category: 'grass', method: 'Seed', difficulty: 1 },
  { id: 'SOSE', common_name: 'Texas Mountain Laurel', latin_name: 'Dermatophyllum secundiflorum', category: 'shrub', method: 'Seed', difficulty: 4 },
  { id: 'PRAN', common_name: 'Chickasaw Plum', latin_name: 'Prunus angustifolia', category: 'shrub', method: 'Seed', difficulty: 3 },
  { id: 'ULCR', common_name: 'Cedar Elm', latin_name: 'Ulmus crassifolia', category: 'canopy', method: 'Seed', difficulty: 2 },
] };

function zones(scene) {
  const t = scene === 'trouble';
  const cfg = (list, extra) => ({ species_list: list, drain_seconds: 300, purge_delay_seconds: 3600, purge_seconds: 60, ec_min: 50, ec_max: 600, temp_min_f: 65, temp_max_f: 80, stage: 'Cuttings', ...extra });
  return {
    zones: [
      { zone_key: 'zone_1', name: 'Shelf 1', enabled: true, soil_sensor_key: 'soil_zone_1_moisture',
        config: cfg([{ name: 'Bald Cypress', latin: 'Taxodium distichum' }, { name: 'Texas Persimmon', latin: 'Diospyros texana' }], { species_id: 'TADI', profile_id: 1, profile_name: 'Bald Cypress · Cuttings' }),
        latest: { moisture: t ? 9 : 29, read_at: ago(t ? 30 : 1) }, last_watering: { started_at: ago(60 * 20), actual_duration_seconds: 300 } },
      { zone_key: 'zone_2', name: 'Shelf 2', enabled: true, soil_sensor_key: 'soil_zone_2_moisture',
        config: cfg([{ name: 'Buttonbush', latin: 'Cephalanthus occidentalis' }, { name: 'Inland Sea Oats', latin: 'Chasmanthium latifolium' },
          { name: 'Cedar Elm', latin: 'Ulmus crassifolia' }, { name: 'Possumhaw', latin: '' }, { name: 'Frostweed', latin: 'Verbesina virginica' }, { name: 'Turk’s Cap', latin: 'Malvaviscus arboreus' }], { stage: 'Seedlings' }),
        latest: { moisture: 23, read_at: ago(1) }, last_watering: { started_at: ago(60 * 24 * 6), actual_duration_seconds: 240 } },
      { zone_key: 'zone_3', name: 'Shelf 3', enabled: !t, soil_sensor_key: 'soil_zone_3_moisture',
        config: cfg([{ name: 'Texas Mountain Laurel', latin: 'Dermatophyllum secundiflorum' }, { name: 'Chickasaw Plum', latin: 'Prunus angustifolia' }, { name: 'Cedar Elm', latin: 'Ulmus crassifolia' }], { purge_seconds: 0, stage: 'Seeds' }),
        latest: { moisture: 14, read_at: ago(1) }, last_watering: { started_at: ago(60 * 24 * 9), actual_duration_seconds: 300 } },
    ],
    engine: t ? { active_cycle: null, queue: [{ zone_key: 'zone_2', trigger_source: 'manual' }] }
      : { active_cycle: null, queue: [], pending_purges: [] },
  };
}
const RULES = {
  zone_1: { enabled: true, sensor_key: 'soil_zone_1_moisture', trigger_below: 12, recovered_above: 21, run_duration_seconds: 300, minimum_interval_minutes: 240, max_cycles_per_day: 4, sensor_offline_behavior: 'lockout' },
  zone_2: { enabled: true, sensor_key: 'soil_zone_2_moisture', trigger_below: 19, recovered_above: 23, run_duration_seconds: 240, minimum_interval_minutes: 180, sensor_offline_behavior: 'lockout' },
  zone_3: { enabled: true, sensor_key: 'soil_zone_3_moisture', trigger_below: 15, recovered_above: 24, run_duration_seconds: 300, minimum_interval_minutes: 240, max_cycles_per_day: 3, sensor_offline_behavior: 'ignore' },
};
const SENSORS = { sensors: [
  { type: 'soil', measurements: [
    { sensor_key: 'soil_zone_1_temperature', name: 'temperature', value: 25.6 }, { sensor_key: 'soil_zone_1_ec', name: 'ec', value: 154 },
    { sensor_key: 'soil_zone_2_temperature', name: 'temperature', value: 25.4 }, { sensor_key: 'soil_zone_2_ec', name: 'ec', value: 70 },
    { sensor_key: 'soil_zone_3_temperature', name: 'temperature', value: 24.4 }, { sensor_key: 'soil_zone_3_ec', name: 'ec', value: 71 }] },
  { type: 'reservoir_sensor', measurements: [{ name: 'level', value: 94, read_at: ago(1) }] },
] };

const EVENTS = [
  ['info', 'relay_controller_recovered', 'relay controller reachable again', 'safety_supervisor', 22],
  ['error', 'relay_controller_unreachable', 'relay controller unreachable', 'safety_supervisor', 23],
  ['info', 'lighting_override_expired', 'lighting override expired; returning to schedule', 'manual_web', 60 * 14],
  ['info', 'irrigation_cycle_complete', 'zone zone_1 irrigation complete', 'system', 60 * 20, { zone: 'zone_1', result: 'complete' }],
  ['info', 'irrigation_cycle_started', 'zone zone_1 irrigation started', 'system', 60 * 20 + 6, { zone: 'zone_1' }],
  ['info', 'moisture_trigger', 'zone_1 moisture 11.8 below 12', 'system', 60 * 20 + 7, { zone: 'zone_1' }],
  ['warning', 'automation_disabled', 'irrigation automation disabled', 'maria', 60 * 30],
  ['info', 'automation_enabled', 'irrigation automation enabled', 'austin', 60 * 29],
  ['info', 'zone_config_updated', 'irrigation zone zone_2 updated', 'api', 60 * 40],
  ['warning', 'safety_lockout', 'pump ran past its limit', 'safety_supervisor', 60 * 50, { lockout: 'pump_max_runtime' }],
  ['info', 'safety_lockout_cleared', 'lockout pump_max_runtime cleared', 'austin', 60 * 49, { lockout: 'pump_max_runtime' }],
].map(([level, event_type, message, actor, min, details], i) => ({ id: 100 - i, level, event_type, message, actor, occurred_at: ago(min), details_json: details ? JSON.stringify(details) : undefined }));

function series(hours, base, amp) {
  const out = [];
  const step = hours <= 24 ? 5 / 60 : 1;
  for (let h = hours; h >= 0; h -= step) {
    const t = Date.now() - h * 3600e3;
    const v = base + amp * Math.sin(t / 3600e3 / 7) + (amp / 3) * Math.sin(t / 3600e3 / 1.3);
    out.push({ t, v: Math.round(v * 10) / 10, lo: Math.round((v - amp / 6) * 10) / 10, hi: Math.round((v + amp / 6) * 10) / 10 });
  }
  return out;
}

function picture(label, hue) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="640" height="400"><rect width="640" height="400" fill="hsl(${hue},18%,24%)"/>` +
    Array.from({ length: 24 }, (_, i) => `<circle cx="${60 + (i % 8) * 74}" cy="${70 + Math.floor(i / 8) * 120}" r="${18 + (i * 7) % 14}" fill="hsl(${100 + (i * 13) % 40},45%,${34 + (i * 5) % 16}%)"/>`).join('') +
    `<text x="20" y="388" fill="#F0E8D4" font-family="monospace" font-size="14">${label} (demo picture)</text></svg>`;
  return 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg);
}

// cameras: 'on' (the add-on installed and answering), 'none' (not
// installed) or 'down' (installed, not answering).
export function demoUnit({ scene = 'normal', role = 'Steward', online = true, cameras = 'on' } = {}) {
  const t = scene === 'trouble';
  const maintenance = t;
  const shelves = buildShelves({ zonesResp: zones(scene), sensorsResp: SENSORS, rules: RULES, maintenance });
  const lighting = { relay_state: t ? 'off' : 'on', schedule: { on_time: '07:30', off_time: '17:05' },
    override: t ? { mode: 'on', until: ago(-75), actor: 'manual_touch', since: ago(45) } : null };
  const safety = t ? { emergency_stop: { active: true }, lockouts: [
    { key: 'pump_max_runtime', reason: 'pump ran 412 s, limit 360 s', auto: false, since: ago(18) },
    { key: 'reservoir_sensor_offline', reason: 'no level reading for 9 minutes', auto: true, since: ago(9) }] } : { emergency_stop: { active: false }, lockouts: [] };
  // The same shape useUnitState returns.
  const state = {
    ready: true, connection: online ? 'online' : 'offline', shelves, species: buildSpeciesCatalog(SPECIES),
    reservoir: 94, reservoirOnline: !t, reservoirCutoff: 5, rackStatus: t ? 'Fault' : 'Operational',
    lockouts: buildLockouts(safety), lockoutInfo: safety.lockouts, latched: buildLatched(safety),
    log: [], events: EVENTS, clock: '', lastSync: '14:21', estop: t, maintenance,
    rack: buildRackLighting({ lighting, fans: null, relays: { relays: [] } }),
    automation: { enabled: true, window: { start: '09:15', end: '13:00' } },
    toast: t ? { text: 'Water: no reply from the controller. Check the status before retrying.', at: 0 } : null,
  };
  const yes = () => ok(true);
  const actions = new Proxy({ refresh: () => ok(), dismissToast: () => {} }, { get: (o, k) => (k in o ? o[k] : yes) });
  const cams = [{ camera_key: 'shelf-1', name: 'Shelf 1 camera', zone_key: 'zone_1', enabled: true, layout: { trays: [{ name: 'Tray A', rows: 4, cols: 8, tags: [0, 1, 2, 3], blocks: [{ batch_code: 'M-07', from: 1, to: 16 }] }] },
    latest: { id: 41, captured_at: ago(12), has_image: true }, batches: [{ batch_code: 'M-07', species: 'Taxodium distichum', with_plant: 14, pots: 16, green_pct: 22.4, count_current: 15 }] }];
  const vision = { cameras: cams, insights: !!role, capture_requested: false,
    alerts: [{ id: 3, kind: 'plants_lost', message: 'Batch M-07 lost 2 plants on camera since yesterday', opened_at: ago(200), acked_at: null }],
    settings: { enabled: true, interval_minutes: 150, only_when_lit: true, keep_days: 14, plants_lost_alert: 2, green_drop_pct: 30, silent_minutes: 360 } };
  const batches = [
    { id: 1, batch_code: 'M-07', species: 'Taxodium distichum', source: 'Pedernales cutting bank', started_on: '2026-10-20', method: 'direct_stick', container: '2.5 in pot', medium: 'Coir and perlite', count_started: 16, count_current: 15, zone_key: 'zone_1', status: 'active', notes: '' },
    { id: 2, batch_code: 'S-12', species: 'Cephalanthus occidentalis', source: 'Creek margin', started_on: '2026-11-02', method: 'flood_tray', count_started: 40, count_current: 31, zone_key: 'zone_2', status: 'rooted' },
    { id: 3, batch_code: 'S-03', species: 'Prunus angustifolia', source: 'Fence line', started_on: '2026-08-11', method: 'cold_moist_strat', count_started: 24, count_current: 18, zone_key: '', status: 'planted_out' },
  ];
  const batchDetail = (id) => ({ ...batches.find((b) => b.id === id), log: [
    { id: 1, date: '2026-10-20', event: 'started', count: 16, zone_key: 'zone_1', note: '' },
    { id: 2, date: '2026-11-14', event: 'counted', count: 15, note: 'One soft at the base' }] });
  const users = [{ username: 'austin', role: 'admin', enabled: true }, { username: 'maria', role: 'operator', enabled: true }, { username: 'intern', role: 'viewer', enabled: false }];
  const sched = { lights: { enabled: true, timezone: 'America/Chicago', on_time: '07:30', off_time: '17:05', days: [] }, fans: { enabled: true, timezone: 'America/Chicago', on_time: '13:30', off_time: '14:30', days: ['mon', 'wed', 'fri', 'sat', 'sun'] } };
  const profiles = [{ id: 1, species_id: 'TADI', stage: 'Cuttings', name: 'Bald Cypress · Cuttings', settings: { moisture: { trigger_below: 12, recovered_above: 21, run_duration_seconds: 300 } } },
    { id: 2, species_id: 'TADI', stage: 'Seeds', name: 'Bald Cypress · Seeds', settings: {} }];
  const getSeries = async (period) => {
    const hours = { '24 Hours': 24, '7 Days': 168, '30 Days': 720, Season: 2160 }[period] || 168;
    const per = shelves.filter((s) => s.active).map((s, i) => {
      const mk = (pts, target, color) => ({ series: [{ n: s.n, color, label: 'Shelf ' + s.n, points: pts, target }] });
      const mo = series(hours, s.lo + 5, 6), te = series(hours, 76 - i, 3), ec = series(hours, 120 + i * 30, 40);
      const runs = [0.15, 0.45, 0.8].map((f) => { const t0 = Date.now() - hours * 3600e3 * (1 - f); return { t0, t1: t0 + 300e3, mins: 5, source: 'moisture' }; });
      return { n: s.n, runs, moist: { ...mk(mo, [s.lo, s.hi]), y: [0, 40] }, temp: { ...mk(te, s.tempBand), y: [60, 90] }, ec: { ...mk(ec, s.ecBand), y: [0, 700] } };
    });
    return { range: { fromMs: Date.now() - hours * 3600e3, toMs: Date.now() }, perShelf: per,
      water: [0, 5, 0, 0, 4.8, 0, 5, 0, 0, 0, 5, 0, 4.9, 0],
      adherence: per.map((p, i) => ({ n: p.n, ecBand: [50, 600], ec: { pct: 92 - i * 7, n: hours }, tempBand: [65, 80], temp: { pct: 88 - i * 4, n: hours } })) };
  };
  const svc = {
    login: (u) => ok({ user: { username: u, role: 'admin' } }), setup: (u) => ok({ user: { username: u, role: 'admin' } }), logout: yes,
    vision: {
    status: () => ok(vision), captures: () => ok({ captures: [{ id: 41, captured_at: ago(12) }, { id: 40, captured_at: ago(162) }] }),
    capture: () => ok({ capture: cams[0].latest, plants: { found: [{ x: 0.08, y: 0.1, w: 0.1, h: 0.16 }, { x: 0.2, y: 0.1, w: 0.1, h: 0.16 }, { x: 0.32, y: 0.42, w: 0.1, h: 0.16 }],
      names: [{ species: 'Bald Cypress', why: 'on this shelf' }, { species: 'Texas Persimmon', why: 'on this shelf' }, { species: '', why: 'unsure' }],
      candidates: [{ name: 'Bald Cypress' }, { name: 'Texas Persimmon' }], tally: { 'Bald Cypress': 1, 'Texas Persimmon': 1, '': 1 },
      ai: { available: true, model: 'vision', at: ago(11), result: { summary: 'Most cuttings look firm and green. Two in the back row are leaning.', concerns: ['Pot 7 looks yellow at the tips.'] } } }, batches: cams[0].batches }),
    water: () => ok({ hours: 48, measures: series(48, 20, 3).filter((_, i) => i % 3 === 0).map((p) => ({ at: new Date(p.t).toISOString(), leaf_pct: p.v })),
      moisture: series(48, 20, 6).map((p) => ({ at: new Date(p.t).toISOString(), avg: p.v })), waterings: [{ started_at: ago(60 * 20), ended_at: ago(60 * 20 - 10) }],
      responses: [{ started_at: ago(60 * 20), minutes: 5, moisture_before: 11.8, moisture_after: 24.1, leaf_before: 19.2, leaf_after: 20.4, leaf_change_pct: 6.2 }] }),
    livePlants: () => ok({ plants: [] }), assess: yes, putPlants: () => ok(null), removePlants: () => ok(null),
    captureNow: yes, ackAlert: yes, saveCamera: yes, removeCamera: yes, saveSettings: yes,
    devices: () => ok({ devices: [{ id: 1, name: 'rack-pi', last_seen_at: ago(2) }] }), createDevice: (name) => ok({ id: 2, name, token: 'demo-token-not-real' }), removeDevice: yes,
    },
    imageUrl: () => picture('Shelf 1 camera', 150), liveUrl: () => picture('live', 150), logCount: yes,
    batches: () => ok({ batches }), batch: (id) => ok(batchDetail(id)), createBatch: (b) => ok({ ...b, id: 9, log: [] }), updateBatch: (id, b) => ok({ ...batchDetail(id), ...b }),
    logBatch: (id) => ok(batchDetail(id)), removeBatch: () => ok(null),
    exportUrls: { batches: '#', log: '#' },
    cycles: () => ok({ cycles: [{ started_at: ago(60 * 3), actual_duration_seconds: 300, result: 'complete' }, { started_at: ago(60 * 1.2), actual_duration_seconds: 240, result: 'complete' }] }),
    lightingSchedule: () => ok(sched.lights), fansSchedule: () => ok(sched.fans), updateLightingSchedule: yes, updateFansSchedule: yes,
    settings: () => ok({ settings: { automation: state.automation, safety: { min_reservoir_level: 5 } } }), updateSettings: yes,
    series: () => ok({ points: series(168, 20, 6).map((p) => ({ hour_start: new Date(p.t).toISOString(), avg_value: p.v })) }),
    profiles: { list: () => ok(profiles), save: (b) => ok({ id: 7, ...b }), update: yes, remove: yes },
    eventsSince: () => ok({ events: EVENTS }), listUsers: () => ok({ users }), createUser: yes, updateUser: yes, removeUser: () => ok(null),
    box: () => ok({ hostname: 'propagation-01', build: 'v0.9.3-abc', installed_at: ago(60 * 24 * 2), daemon_uptime_seconds: 93600, host_uptime_seconds: 412000, cpu_temp_c: 48.2,
      disk_free_bytes: 21e9, disk_size_bytes: 29e9, network: { kind: 'wifi', name: 'FieldStation', signal_dbm: -58, address: '192.168.1.40' } }),
  };
  const push = { supported: true, signedIn: !!role, enabled: true, categories: [
    { k: 'watering', label: 'Watering', sub: 'A soak starts, finishes, is skipped or fails' },
    { k: 'dry', label: 'Shelf below its band', sub: 'A shelf drops under its watering band' },
    { k: 'reservoir', label: 'Reservoir', sub: 'Pump lockouts and the all-clear' },
    { k: 'faults', label: 'Sensors & faults', sub: 'A probe or device going offline (off by default)' },
    { k: 'cameras', label: 'Shelf cameras', sub: 'A batch loses plants or green cover on camera' },
    { k: 'summary', label: 'Weekly summary', sub: 'Monday morning: last week’s waterings' }], prefs: { watering: true, dry: true, reservoir: true, faults: false, cameras: true, summary: true },
    permission: 'granted', busy: false, error: null, tested: false, enable: yes, disable: yes, setPref: yes, test: yes };
  return {
    state, actions, svc, push, getSeries, signInRequest: 0, setupRequired: false,
    cameras: { checked: true, installed: cameras !== 'none', up: cameras === 'on', title: 'Cameras' },
    session: role ? { name: role === 'Steward' ? 'austin' : role === 'Grower' ? 'maria' : 'intern', role } : null,
    onSignedIn: () => {}, signOut: () => {},
  };
}

export function useDemoUnit(opts) {
  return React.useMemo(() => demoUnit(opts), [opts.scene, opts.role, opts.online, opts.cameras]); // eslint-disable-line react-hooks/exhaustive-deps
}
