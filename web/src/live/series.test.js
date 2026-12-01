// The Environmental tab's numbers: water buckets, adherence, Y bounds, and
// telling a missing probe from a failed read.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { api } from './api.js';
import { getEnvSeries, yBounds } from './series.js';

const HOUR = 3600e3;
const shelf = { n: '02', zoneKey: 'zone_2', sensorKey: 'soil_zone_2_moisture', active: true, hasRule: true, lo: 40, hi: 60, ecBand: [500, 1500], tempBand: null };
const agg = (t, v) => ({ hour_start: new Date(t).toISOString(), avg_value: v, min_value: v - 1, max_value: v + 1 });

afterEach(() => vi.restoreAllMocks());

describe('yBounds', () => {
  it('falls back to the defaults with no data', () => {
    expect(yBounds([], 0, 60, 5, 0)).toEqual([0, 60]);
  });
  it('keeps a target band outside the data on screen', () => {
    const [lo, hi] = yBounds([{ points: [{ lo: 50, hi: 52 }], target: [20, 30] }], 0, 60, 5);
    expect(lo).toBeLessThanOrEqual(20);
    expect(hi).toBeGreaterThanOrEqual(52);
  });
  it('clamps to the floor and keeps four steps of height', () => {
    const [lo, hi] = yBounds([{ points: [{ lo: 1, hi: 2 }] }], 0, 60, 5, 0);
    expect(lo).toBe(0);
    expect(hi - lo).toBeGreaterThanOrEqual(20);
  });
});

describe('getEnvSeries', () => {
  it('buckets pump minutes, skips drains and refusals, and scores adherence', async () => {
    const now = Date.now();
    vi.spyOn(api, 'series').mockImplementation(async (key) => {
      if (key.endsWith('_moisture')) return { points: [agg(now - 3 * HOUR, 45), agg(now - 2 * HOUR, 50)] };
      if (key.endsWith('_ec')) return { points: [agg(now - 3 * HOUR, 400), agg(now - 2 * HOUR, 900)] };
      const e = new Error('no such sensor'); e.status = 404; throw e;
    });
    vi.spyOn(api, 'cycles').mockResolvedValue({ cycles: [
      { zone_key: 'zone_2', started_at: new Date(now - 5 * HOUR).toISOString(), actual_duration_seconds: 300, result: 'completed', trigger_source: 'moisture' },
      { zone_key: 'zone_2', started_at: new Date(now - 4 * HOUR).toISOString(), actual_duration_seconds: 0, result: 'completed', trigger_source: 'drain' },
      { zone_key: 'zone_2', started_at: new Date(now - 4 * HOUR).toISOString(), actual_duration_seconds: 120, result: 'locked_out', trigger_source: 'manual' },
    ] });
    const r = await getEnvSeries('24 Hours', [shelf]);
    expect(r.errors).toBe(0);
    expect(r.water.reduce((a, b) => a + b, 0)).toBe(5);
    expect(r.perShelf).toHaveLength(1);
    expect(r.perShelf[0].runs).toHaveLength(1);
    expect(r.adherence).toEqual([{ n: '02', ecBand: [500, 1500], ec: { pct: 50, n: 2 }, tempBand: null, temp: null }]);
  });

  it('counts a running watering from its start, but not a running drain', async () => {
    const now = Date.now();
    vi.spyOn(api, 'series').mockResolvedValue({ points: [] });
    vi.spyOn(api, 'cycles').mockResolvedValue({ cycles: [
      { zone_key: 'zone_2', started_at: new Date(now - 120e3).toISOString(), actual_duration_seconds: null, result: 'running', trigger_source: 'manual' },
      { zone_key: 'zone_2', started_at: new Date(now - 60e3).toISOString(), actual_duration_seconds: null, result: 'running', trigger_source: 'drain' },
    ] });
    const r = await getEnvSeries('24 Hours', [shelf]);
    const mins = r.water.reduce((a, b) => a + b, 0);
    expect(mins).toBeGreaterThanOrEqual(2);
    expect(mins).toBeLessThan(2.5);
  });

  it('keeps who asked for each run, blank when nobody did', async () => {
    const now = Date.now();
    vi.spyOn(api, 'series').mockResolvedValue({ points: [agg(now - 3 * HOUR, 45)] });
    vi.spyOn(api, 'cycles').mockResolvedValue({ cycles: [
      { zone_key: 'zone_2', started_at: new Date(now - 3 * HOUR).toISOString(), actual_duration_seconds: 60, result: 'completed', trigger_source: 'manual', requested_by: 'ana' },
      { zone_key: 'zone_2', started_at: new Date(now - 2 * HOUR).toISOString(), actual_duration_seconds: 60, result: 'completed', trigger_source: 'manual', requested_by: 'Rack Console' },
      { zone_key: 'zone_2', started_at: new Date(now - HOUR).toISOString(), actual_duration_seconds: 60, result: 'completed', trigger_source: 'moisture' },
    ] });
    const r = await getEnvSeries('24 Hours', [shelf]);
    expect(r.perShelf[0].runs.map((x) => x.by)).toEqual(['ana', 'Rack Console', '']);
  });

  it('counts failed reads apart from missing probes', async () => {
    vi.spyOn(api, 'series').mockRejectedValue(Object.assign(new Error('no reply'), { status: undefined }));
    vi.spyOn(api, 'cycles').mockRejectedValue(new Error('no reply'));
    const r = await getEnvSeries('7 Days', [shelf]);
    expect(r.perShelf).toEqual([]);
    expect(r.errors).toBe(4);
  });
});
