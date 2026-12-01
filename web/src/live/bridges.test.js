// The stores' own logic: list reads resolve to arrays, profiles cross in the
// modal's field names, and sign-in resolves to the dashboard session.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { api } from './api.js';
import { makeBatchStore, profiles, accounts, loadHistory, shelfOptions } from './bridges.js';

afterEach(() => vi.restoreAllMocks());

describe('stores', () => {
  it('resolve list reads to the array', async () => {
    vi.spyOn(api, 'batches').mockResolvedValue({ batches: [{ id: 1 }] });
    expect(await makeBatchStore([]).list()).toEqual([{ id: 1 }]);
  });

  it('names shelves by number', () => {
    expect(shelfOptions([{ zoneKey: 'zone_2', n: '02' }])).toEqual([{ key: 'zone_2', name: 'Shelf 2' }]);
  });
});

describe('profiles', () => {
  it('lists profiles in the modal field names and saves them back as settings', async () => {
    vi.spyOn(api, 'speciesProfiles').mockResolvedValue({ profiles: [{ id: 3, name: 'Seeds', stage: 'Seeds', species_id: 'ILDE',
      settings: { moisture: { trigger_below: 41.6, minimum_interval_minutes: 90 }, ec: { min: 500, max: 1500 } } }] });
    const [p] = await profiles.list('ILDE');
    expect(p).toEqual({ id: 3, name: 'Seeds', stage: 'Seeds', speciesId: 'ILDE', fields: { lo: 42, minIntervalMin: 90, ecLo: 500, ecHi: 1500 } });
    const create = vi.spyOn(api, 'createProfile').mockResolvedValue({ id: 9 });
    const fields = { lo: 40, hi: 60, durMin: 5, drainMin: 5, purgeAfterMin: 60, purgeSec: 30, minIntervalMin: 240, maxCycles: 4, ecLo: 500, ecHi: 1500, tempLo: 68, tempHi: 78 };
    await profiles.create({ speciesId: 'ILDE', stage: 'Seeds', name: 'n', fields });
    expect(create.mock.calls[0][0]).toEqual({ species_id: 'ILDE', stage: 'Seeds', name: 'n', settings: {
      moisture: { trigger_below: 40, recovered_above: 60, run_duration_seconds: 300, drain_seconds: 300, purge_delay_seconds: 3600,
        purge_seconds: 30, minimum_interval_minutes: 240, max_cycles_per_day: 4 },
      ec: { min: 500, max: 1500 }, temp: { min: 68, max: 78 } } });
  });
});

describe('accounts and history', () => {
  it('signs in to a dashboard session', async () => {
    vi.spyOn(api, 'login').mockResolvedValue({ user: { username: 'g', role: 'operator' } });
    expect(await accounts.login('g', 'pw')).toEqual({ name: 'g', role: 'Grower', code: 'operator', canOperate: true, canConfigure: false });
  });

  it('reads the event log over a period by name', async () => {
    const since = vi.spyOn(api, 'eventsSince').mockResolvedValue({ events: [] });
    const before = Date.now();
    await loadHistory('24 Hours');
    const from = new Date(since.mock.calls[0][0]).getTime();
    expect(before - from).toBeGreaterThanOrEqual(24 * 3600e3 - 1000);
    expect(before - from).toBeLessThan(24 * 3600e3 + 1000);
  });
});
