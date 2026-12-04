// Hook tests — audit 3.1 (rejections become a toast), 3.5 (timeouts are
// attached, in-flight guard), and the per-shelf zone-key routing (3.8).
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act, waitFor } from '@testing-library/react';
import { useUnitState, TOAST_MS } from './useUnitState.js';
import { BASE } from './api.js';

const NOW = Date.now();
const iso = (agoMs) => new Date(NOW - agoMs).toISOString();

const GETS = {
  '/health': { status: 'ok' },
  '/irrigation/zones': {
    zones: [{
      zone_key: 'zone_3', name: 'Shelf 3', enabled: true, soil_sensor_key: 'soil_zone_3_moisture',
      config: { species: 'Possumhaw Holly' }, latest: { moisture: 41, read_at: iso(2e3) },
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
  '/species': { species: [] },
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
    expect(state.pumpOn).toBe(false);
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
    await act(async () => { ok = await result.current[1].water(result.current[0].shelves[0]); });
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
    installFetch((path) => (path.endsWith('/drain') ? json(409, { error: 'zone already running' }) : json(200, {})));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    await act(async () => { await result.current[1].drain(result.current[0].shelves[0]); });
    expect(result.current[0].toast.text).toContain('already running');
    act(() => { result.current[1].dismissToast(); });
    expect(result.current[0].toast).toBeNull();

    await act(async () => { await result.current[1].drain(result.current[0].shelves[0]); });
    expect(result.current[0].toast).toBeTruthy();
    await waitFor(() => expect(result.current[0].toast).toBeNull(), { timeout: TOAST_MS + 2000 });
  }, 10000);

  it('a successful command resolves true and refreshes without a toast', async () => {
    installFetch(() => json(200, { accepted: true }));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    const before = calls.length;
    let ok;
    await act(async () => { ok = await result.current[1].stop(result.current[0].shelves[0]); });
    expect(ok).toBe(true);
    expect(result.current[0].toast).toBeNull();
    expect(calls.find((c, i) => i >= before && c.path === '/irrigation/zones/zone_3/stop')).toBeTruthy();
    expect(calls.filter((c, i) => i >= before && c.path === '/health').length).toBeGreaterThan(0);
  });

  it('dashboard lighting override carries expires_minutes; auto clears it', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    await act(async () => { await result.current[1].lights(true, { expiresMinutes: 120 }); });
    const on = calls.find((c) => c.path === '/lighting/on');
    expect(JSON.parse(on.opts.body)).toEqual({ actor: 'manual_web', expires_minutes: 120 });
    await act(async () => { await result.current[1].lights(false); });
    expect(JSON.parse(calls.find((c) => c.path === '/lighting/off').opts.body)).toEqual({ actor: 'manual_web' });
    await act(async () => { await result.current[1].lights('auto'); });
    expect(calls.find((c) => c.path === '/lighting/auto')).toBeTruthy();
  });

  it('routes enable/disable by the live zone key, not the shelf number', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    await act(async () => { await result.current[1].setShelfEnabled('03', false); });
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

  // 2026-11-10: fans ride their own scheduler; a manual toggle is a timed
  // override via /fans/{on,off}, 'auto' clears it; automation + window are
  // read from settings.
  it('reads fan override + automation, and toggles fans through /fans', async () => {
    installFetch((path) => json(200, { state: 'off', relay_state: 'off' }));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    const [state, actions] = result.current;
    expect(state.fanOn).toBe(true);
    expect(state.fanOverride).toEqual({ mode: 'on', until: null, actor: 'manual_touch', since: '2026-11-18T01:13:24Z' });
    expect(state.automation).toEqual({ enabled: true, window: { start: '07:45', end: '11:00' } });
    await act(async () => { await actions.fans(false); });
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

describe('purge (2026-11-13)', () => {
  it('posts a hand purge to the drain endpoint with purge:true, attributed to the surface', async () => {
    installFetch(() => json(202, { status: 'started', purge: true }));
    const { result } = renderHook(() => useUnitState('manual_touch'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].purge(result.current[0].shelves[0]); });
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
    await act(async () => { ok = await result.current[1].purge(result.current[0].shelves[0]); });
    expect(ok).toBe(false);
    expect(result.current[0].toast.text).toMatch(/Purge: purge is off/);
  });
});

// v2 control center (2026-12-04): calls the old screens never made.
describe('v2 additions', () => {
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

  const shelfFields = { species: 'Possumhaw Holly', tag: 'ILEX DECIDUA', lo: 30, hi: 45, durMin: 4, drainMin: 3,
    purgeAfterMin: 0, purgeSec: 0, ecLo: 0, ecHi: 0, tempLo: 60, tempHi: 80 };

  it('saves a paused shelf without turning it on, and sends the new rule fields', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => {
      ok = await result.current[1].assign('03', { ...shelfFields, enabled: false, ruleEnabled: false,
        offlineBehavior: 'ignore', minIntervalMin: 0, maxCycles: null });
    });
    expect(ok).toBe(true);
    const patch = calls.find((c) => c.opts.method === 'PATCH' && c.path === '/irrigation/zones/zone_3');
    expect(JSON.parse(patch.opts.body).enabled).toBe(false);
    const put = calls.find((c) => c.opts.method === 'PUT' && c.path === '/irrigation/zones/zone_3/moisture-control');
    expect(JSON.parse(put.opts.body)).toMatchObject({ enabled: false, sensor_offline_behavior: 'ignore',
      minimum_interval_minutes: 0, max_cycles_per_day: null, trigger_below: 30, recovered_above: 45, run_duration_seconds: 240 });
  });

  it('an older caller still turns the shelf on and keeps the rule switch', async () => {
    installFetch(() => json(200, {}));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    await act(async () => { await result.current[1].assign('03', shelfFields); });
    const patch = calls.find((c) => c.opts.method === 'PATCH' && c.path === '/irrigation/zones/zone_3');
    expect(JSON.parse(patch.opts.body).enabled).toBe(true);
    const put = calls.find((c) => c.opts.method === 'PUT' && c.path === '/irrigation/zones/zone_3/moisture-control');
    expect(JSON.parse(put.opts.body)).toMatchObject({ sensor_offline_behavior: 'lockout', max_cycles_per_day: 4 });
  });

  it('says "partial" when the shelf saved but its moisture rule did not', async () => {
    installFetch((path, opts) => (opts.method === 'PUT' ? json(400, { error: 'run_duration_seconds must be > 0' }) : json(200, {})));
    const { result } = renderHook(() => useUnitState('manual_web'));
    await waitFor(() => expect(result.current[0].ready).toBe(true));
    let ok;
    await act(async () => { ok = await result.current[1].assign('03', shelfFields); });
    expect(ok).toBe('partial');
    expect(result.current[0].toast.text).toMatch(/Moisture rule: run_duration/);
  });
});
