// Hook tests: rejections become a toast, timeouts are attached, every shelf
// action routes by zone key, overrides lapse, and assign writes both the zone
// and its moisture rule.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act, waitFor } from '@testing-library/react';
import { useUnitState, TOAST_MS, MANUAL_OVERRIDE_MIN } from './useUnitState.js';
import { BASE } from './api.js';

const NOW = Date.now();
const iso = (agoMs) => new Date(NOW - agoMs).toISOString();

const GETS = {
  '/health': { status: 'ok' },
  '/irrigation/zones': {
    zones: [{
      zone_key: 'zone_3', name: 'Shelf 3', enabled: true, soil_sensor_key: 'soil_zone_3_moisture',
      config: { species_list: [{ name: 'Possumhaw Holly' }] }, latest: { moisture: 41, read_at: iso(2e3) },
    }],
    engine: { active_cycle: null, queue: [] },
  },
  '/sensors': { sensors: [{ type: 'reservoir_sensor', measurements: [{ name: 'level', value: 61, read_at: iso(2e3) }] }] },
  '/lighting/status': { relay_state: 'off', schedule: { on_time: '06:00', off_time: '19:00' } },
  '/relays': { relays: [] },
  '/events?limit=10': { events: [] },
  '/safety/status': { emergency_stop: { active: false }, lockouts: [] },
  '/settings': { settings: { automation: { enabled: true, watering_window: { start: '07:45', end: '11:00' } } } },
  '/fans/status': { state: 'manual_on', relay_state: 'on', override: { mode: 'on', until: null, actor: 'manual_touch', since: '2026-11-18T01:13:24Z' } },
  '/species': { species: [{ id: 'ILDE', common_name: 'Possumhaw Holly', latin_name: 'Ilex decidua', category: 'shrub', method: 'cuttings' }] },
  '/irrigation/zones/zone_3/moisture-control': { trigger_below: 45, recovered_above: 60, run_duration_seconds: 300 },
};

const json = (status, body) => Promise.resolve({
  ok: status >= 200 && status < 300, status, statusText: 'x',
  json: () => Promise.resolve(body),
});

let calls;
function installFetch(onPost) {
  calls = [];
  global.fetch = vi.fn((url, opts = {}) => {
    const path = url.replace(BASE, '');
    calls.push({ path, opts });
    if (opts.method && opts.method !== 'GET') return onPost(path, opts);
    const body = GETS[path];
    return body ? json(200, body) : json(404, { error: 'not found ' + path });
  });
}

beforeEach(() => { vi.useRealTimers(); });
afterEach(() => { vi.restoreAllMocks(); delete global.fetch; });

describe('useUnitState', () => {
  it('loads a snapshot and attaches a timeout signal to every GET', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    const [state] = result.current;
    expect(state.shelves).toHaveLength(1);
    expect(state.shelves[0].n).toBe('03');
    expect(state.reservoir).toBe(61);
    expect(state.reservoirOnline).toBe(true);
    expect(state.lastSync).toMatch(/^\d\d:\d\d$/);
    expect(state.connection).toBe('online');
    expect(state.rack.pumpOn).toBe(false);
    expect(state.toast).toBeNull();
    const gets = calls.filter((c) => !c.opts.method || c.opts.method === 'GET');
    expect(gets.length).toBeGreaterThan(0);
    for (const c of gets) expect(c.opts.signal).toBeInstanceOf(AbortSignal);
  });

  it('turns a rejected command into a toast with the backend message, and resolves false', async () => {
    installFetch((path) => {
      if (path.endsWith('/run')) return json(423, { error: 'pump is locked out: pump_max_runtime' });
      return json(200, {});
    });
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));

    let ok;
    await act(async () => { ok = await result.current[1].water(result.current[0].shelves[0].zoneKey); });
    expect(ok).toBe(false);
    expect(result.current[0].toast).toBeTruthy();
    expect(result.current[0].toast.text).toContain('pump is locked out');
    expect(typeof result.current[0].toast.at).toBe('number');
    // the POST went to the shelf's own zone key, attributed to the surface
    const post = calls.find((c) => c.path === '/irrigation/zones/zone_3/run');
    expect(post).toBeTruthy();
    expect(JSON.parse(post.opts.body).actor).toBe('manual_touch');
    expect(post.opts.signal).toBeInstanceOf(AbortSignal);
  });

  it('clears the toast after TOAST_MS and on dismiss', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    installFetch((path) => (path.endsWith('/drain') ? json(409, { error: 'zone already running' }) : json(200, {})));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    await act(async () => { await result.current[1].drain(result.current[0].shelves[0].zoneKey); });
    expect(result.current[0].toast.text).toContain('already running');
    act(() => { result.current[1].dismissToast(); });
    expect(result.current[0].toast).toBeNull();

    await act(async () => { await result.current[1].drain(result.current[0].shelves[0].zoneKey); });
    expect(result.current[0].toast).toBeTruthy();
    act(() => { vi.advanceTimersByTime(TOAST_MS - 100); });
    expect(result.current[0].toast).toBeTruthy();
    act(() => { vi.advanceTimersByTime(200); });
    expect(result.current[0].toast).toBeNull();
  });

  it('a successful command resolves true and refreshes without a toast', async () => {
    installFetch(() => json(200, { accepted: true }));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    const before = calls.length;
    let ok;
    await act(async () => { ok = await result.current[1].stop(result.current[0].shelves[0].zoneKey); });
    expect(ok).toBe(true);
    expect(result.current[0].toast).toBeNull();
    expect(calls.find((c, i) => i >= before && c.path === '/irrigation/zones/zone_3/stop')).toBeTruthy();
    expect(calls.filter((c, i) => i >= before && c.path === '/health').length).toBeGreaterThan(0);
  });

  it('a manual light override lapses after two hours from any screen; auto clears it', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    expect(MANUAL_OVERRIDE_MIN).toBe(120);
    await act(async () => { await result.current[1].lights('on'); });
    const on = calls.find((c) => c.path === '/lighting/on');
    expect(JSON.parse(on.opts.body)).toEqual({ actor: 'manual_touch', expires_minutes: 120 });
    await act(async () => { await result.current[1].lights('off', { expiresMinutes: 0 }); });
    expect(JSON.parse(calls.find((c) => c.path === '/lighting/off').opts.body)).toEqual({ actor: 'manual_touch' });
    await act(async () => { await result.current[1].lights('auto'); });
    expect(calls.find((c) => c.path === '/lighting/auto')).toBeTruthy();
  });

  it('routes enable/disable by the live zone key, not the shelf number', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    await act(async () => { await result.current[1].setShelfEnabled('zone_3', false); });
    const patch = calls.find((c) => c.opts.method === 'PATCH');
    expect(patch.path).toBe('/irrigation/zones/zone_3');
    expect(JSON.parse(patch.opts.body)).toEqual({ enabled: false });
  });

  it('goes offline when the snapshot fails, keeping the last readings', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    const sync = result.current[0].lastSync;
    global.fetch = vi.fn(() => Promise.reject(new TypeError('Failed to fetch')));
    await act(async () => { await result.current[1].refresh(); });
    expect(result.current[0].connection).toBe('offline');
    expect(result.current[0].shelves).toHaveLength(1);
    expect(result.current[0].lastSync).toBe(sync);
  });

  // Fans ride their own scheduler; a manual toggle is a timed override via
  // /fans/{on,off}, 'auto' clears it; automation and its window are read
  // from settings.
  it('reads fan override + automation, and toggles fans through /fans', async () => {
    installFetch((path) => json(200, { state: 'off', relay_state: 'off' }));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    const [state, actions] = result.current;
    expect(state.rack.fanOn).toBe(true);
    expect(state.rack.fanOverride).toEqual({ mode: 'on', until: null, actor: 'manual_touch', since: '2026-11-18T01:13:24Z' });
    expect(state.automation).toEqual({ enabled: true, window: { start: '07:45', end: '11:00' } });
    await act(async () => { await actions.fans('off'); });
    const off = calls.find((c) => c.path === '/fans/off');
    expect(off).toBeTruthy();
    expect(JSON.parse(off.opts.body)).toMatchObject({ actor: 'manual_web', expires_minutes: 120 });
    await act(async () => { await actions.fans('auto'); });
    expect(calls.some((c) => c.path === '/fans/auto')).toBe(true);
    await act(async () => { await actions.setAutomation(false); });
    const s = calls.find((c) => c.path === '/settings' && c.opts.method === 'PUT');
    expect(JSON.parse(s.opts.body)).toEqual({ automation: { enabled: false } });
  });
});

describe('purge', () => {
  it('posts a hand purge to the drain endpoint with purge:true, attributed to the surface', async () => {
    installFetch(() => json(202, { status: 'started', purge: true }));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].purge(result.current[0].shelves[0].zoneKey); });
    expect(ok).toBe(true);
    const call = calls.find((c) => c.path === '/irrigation/zones/zone_3/drain' && c.opts.method === 'POST');
    expect(call).toBeTruthy();
    expect(JSON.parse(call.opts.body)).toMatchObject({ purge: true, actor: 'manual_touch' });
  });
  it('a refused purge (purge off for the zone) becomes a toast and resolves false', async () => {
    installFetch((path) => (path.endsWith('/drain') ? json(409, { error: 'purge is off for this zone (purge_seconds is 0)' }) : json(200, {})));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].purge(result.current[0].shelves[0].zoneKey); });
    expect(ok).toBe(false);
    expect(result.current[0].toast.text).toMatch(/Purge: purge is off/);
  });
});

describe('species register', () => {
  it('holds the catalog in state and keeps asking until /species answers', async () => {
    let speciesUp = false;
    installFetch(() => json(200, {}));
    const base = global.fetch;
    global.fetch = vi.fn((url, opts) => (url.endsWith('/species') && !speciesUp ? json(503, { error: 'busy' }) : base(url, opts)));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    expect(result.current[0].species).toEqual([]);
    speciesUp = true;
    await act(async () => { await result.current[1].refresh(); });
    await waitFor(() => expect(result.current[0].species).toHaveLength(1));
    expect(result.current[0].species[0]).toMatchObject({ id: 'ILDE', species: 'Possumhaw Holly', tag: 'ILEX DECIDUA' });
  });
});

describe('assign', () => {
  const fields = {
    speciesList: [{ name: 'Possumhaw Holly', latin: 'ILEX DECIDUA' }],
    lo: 40, hi: 60, durMin: 7, drainMin: 3, purgeAfterMin: 30, purgeSec: 45,
    ecLo: null, ecHi: null, tempLo: 68, tempHi: 78,
    minIntervalMin: null, maxCycles: null,
    speciesId: 'ILDE', profileId: 0, profileName: '', stage: 'Cuttings',
  };

  it('patches the zone and merges the moisture rule with the stored one', async () => {
    installFetch(() => json(200, {}));
    GETS['/irrigation/zones/zone_3/moisture-control'] = { trigger_below: 45, recovered_above: 60, run_duration_seconds: 300,
      enabled: false, sensor_key: 'probe_x', minimum_interval_minutes: 90, max_cycles_per_day: 2, sensor_offline_behavior: 'skip' };
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].assign('zone_3', fields); });
    expect(ok).toBe(true);
    const patch = calls.find((c) => c.opts.method === 'PATCH' && c.path === '/irrigation/zones/zone_3');
    expect(JSON.parse(patch.opts.body)).toEqual({
      species_list: fields.speciesList, enabled: true,
      drain_seconds: 180, purge_delay_seconds: 1800, purge_seconds: 45,
      ec_min: 0, ec_max: 0, temp_min_f: 68, temp_max_f: 78,
      species_id: 'ILDE', profile_id: 0, profile_name: '', stage: 'Cuttings',
    });
    const put = calls.find((c) => c.opts.method === 'PUT' && c.path === '/irrigation/zones/zone_3/moisture-control');
    expect(JSON.parse(put.opts.body)).toEqual({
      enabled: false, sensor_key: 'probe_x', trigger_below: 40, recovered_above: 60, run_duration_seconds: 420,
      minimum_interval_minutes: 90, max_cycles_per_day: 2, sensor_offline_behavior: 'skip',
    });
    GETS['/irrigation/zones/zone_3/moisture-control'] = { trigger_below: 45, recovered_above: 60, run_duration_seconds: 300 };
  });

  it('keeps the assignment when the rule write is refused, and says so', async () => {
    installFetch((path, opts) => (opts.method === 'PUT' && path.endsWith('/moisture-control')
      ? json(422, { error: 'trigger_below out of range' }) : json(200, {})));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].assign('zone_3', fields); });
    // Truthy for older callers, but not "true": the rule did not save.
    expect(ok).toBe('partial');
    expect(result.current[0].toast.text).toBe('Moisture rule: trigger_below out of range');
  });

  it('does not write the rule when the stored rule cannot be read', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    const fetchOk = global.fetch;
    global.fetch = vi.fn((url, opts = {}) => (url.endsWith('/moisture-control') && (!opts.method || opts.method === 'GET')
      ? json(500, { error: 'database is locked' }) : fetchOk(url, opts)));
    let ok;
    await act(async () => { ok = await result.current[1].assign('zone_3', fields); });
    expect(ok).toBe('partial');
    expect(calls.some((c) => c.opts.method === 'PATCH')).toBe(true);
    expect(calls.some((c) => c.opts.method === 'PUT' && c.path.endsWith('/moisture-control'))).toBe(false);
    expect(result.current[0].toast.text).toBe('Moisture rule: database is locked');
  });

  it('keeps a shelf rule through a failed rule read', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    expect(result.current[0].shelves[0].hasRule).toBe(true);
    const fetchOk = global.fetch;
    global.fetch = vi.fn((url, opts) => (url.endsWith('/moisture-control') ? json(500, { error: 'timeout' }) : fetchOk(url, opts)));
    // assign marks the rules for a re-read; its own read fails too.
    await act(async () => { await result.current[1].assign('zone_3', fields); });
    expect(result.current[0].shelves[0].hasRule).toBe(true);
    expect(result.current[0].shelves[0].lo).toBe(45);
    expect(result.current[0].shelves[0].status).toBe('Dry');
  });

  it('resolves false with a toast when the zone write fails', async () => {
    installFetch((path, opts) => (opts.method === 'PATCH' ? json(403, { error: 'admin only' }) : json(200, {})));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].assign('zone_3', fields); });
    expect(ok).toBe(false);
    expect(result.current[0].toast.text).toBe('Assign: admin only');
    expect(calls.some((c) => c.opts.method === 'PUT')).toBe(false);
  });
});

// The v2 control center: calls and fields the old screens never used.
describe('v2 additions', () => {
  const fields = {
    speciesList: [{ name: 'Possumhaw Holly', latin: 'ILEX DECIDUA' }],
    lo: 30, hi: 45, durMin: 4, drainMin: 3, purgeAfterMin: 0, purgeSec: 0,
    ecLo: 0, ecHi: 0, tempLo: 60, tempHi: 80,
  };

  it('clears one lockout by key, attributed to the surface', async () => {
    installFetch(() => json(200, { status: 'ok' }));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].clearLockout('pump_max_runtime'); });
    expect(ok).toBe(true);
    const call = calls.find((c) => c.path === '/safety/lockouts/pump_max_runtime/clear');
    expect(call.opts.method).toBe('POST');
    expect(JSON.parse(call.opts.body)).toEqual({ actor: 'manual_web' });
  });

  it('a refused lockout clear (a live condition) becomes a toast and resolves false', async () => {
    installFetch(() => json(409, { error: 'lockout "reservoir_low" tracks a live condition and clears itself when the condition resolves' }));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].clearLockout('reservoir_low'); });
    expect(ok).toBe(false);
    expect(result.current[0].toast.text).toMatch(/Clear lockout: .*clears itself/);
  });

  it('keeps the raw events and each lockout with its facts', async () => {
    installFetch(() => json(200, {}));
    GETS['/events?limit=10'] = { events: [{ id: 1, level: 'info', event_type: 'automation_enabled', message: 'x', occurred_at: iso(0) }] };
    GETS['/safety/status'] = { emergency_stop: { active: false }, lockouts: [{ key: 'pump_max_runtime', auto: false, reason: 'ran long' }] };
    try {
      const { result } = renderHook(() => useUnitState('manual_web'));
      await waitFor(() => expect(result.current[0].ready).toBe(true));
      expect(result.current[0].events[0].event_type).toBe('automation_enabled');
      expect(result.current[0].lockoutInfo).toEqual([{ key: 'pump_max_runtime', auto: false, reason: 'ran long' }]);
      expect(result.current[0].latched).toEqual(['pump_max_runtime']);
    } finally {
      GETS['/events?limit=10'] = { events: [] };
      GETS['/safety/status'] = { emergency_stop: { active: false }, lockouts: [] };
    }
  });

  it('saves a paused shelf without turning it on, and sends the rule switch, probe behavior and no daily cap', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => {
      ok = await result.current[1].assign('zone_3', { ...fields, enabled: false, ruleEnabled: false,
        offlineBehavior: 'ignore', minIntervalMin: 0, maxCycles: null, noDailyCap: true });
    });
    expect(ok).toBe(true);
    const patch = calls.find((c) => c.opts.method === 'PATCH' && c.path === '/irrigation/zones/zone_3');
    expect(JSON.parse(patch.opts.body).enabled).toBe(false);
    const put = calls.find((c) => c.opts.method === 'PUT' && c.path === '/irrigation/zones/zone_3/moisture-control');
    expect(JSON.parse(put.opts.body)).toMatchObject({ enabled: false, sensor_offline_behavior: 'ignore',
      minimum_interval_minutes: 0, max_cycles_per_day: null, trigger_below: 30, recovered_above: 45, run_duration_seconds: 240 });
  });

  it('a caller that names none of them turns the shelf on and keeps the stored rule fields', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    await act(async () => { await result.current[1].assign('zone_3', fields); });
    const patch = calls.find((c) => c.opts.method === 'PATCH' && c.path === '/irrigation/zones/zone_3');
    expect(JSON.parse(patch.opts.body).enabled).toBe(true);
    const put = calls.find((c) => c.opts.method === 'PUT' && c.path === '/irrigation/zones/zone_3/moisture-control');
    expect(JSON.parse(put.opts.body)).toMatchObject({ sensor_offline_behavior: 'lockout', max_cycles_per_day: 4 });
  });
});
