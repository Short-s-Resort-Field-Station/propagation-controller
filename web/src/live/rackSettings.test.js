// Rack settings never fall back to defaults: a failed read shows nothing and
// saves nothing, and every write merges into what is stored.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { api } from './api.js';
import { loadRackSettings, saveRackSettings } from './rackSettings.js';

afterEach(() => vi.restoreAllMocks());

const sched = { enabled: true, on_time: '07:30', off_time: '17:05', timezone: 'America/Denver', days: ['mon'] };

describe('loadRackSettings', () => {
  it('rejects when any read fails', async () => {
    vi.spyOn(api, 'lightingSchedule').mockResolvedValue(sched);
    vi.spyOn(api, 'fansSchedule').mockRejectedValue(new Error('no reply'));
    vi.spyOn(api, 'settings').mockResolvedValue({ settings: {} });
    await expect(loadRackSettings()).rejects.toThrow('no reply');
  });
  it('reads the schedules, window and cutoff', async () => {
    vi.spyOn(api, 'lightingSchedule').mockResolvedValue(sched);
    vi.spyOn(api, 'fansSchedule').mockResolvedValue({ ...sched, enabled: false });
    vi.spyOn(api, 'settings').mockResolvedValue({ settings: {
      automation: { enabled: true, watering_window: { start: '07:45', end: '11:00' } },
      safety: { min_reservoir_level: 25 },
    } });
    const r = await loadRackSettings();
    expect(r.lights).toMatchObject({ enabled: true, on: '07:30', off: '17:05' });
    expect(r.fans.enabled).toBe(false);
    expect(r.window).toEqual({ start: '07:45', end: '11:00' });
    expect(r.reservoirCutoff).toBe(25);
  });
});

describe('saveRackSettings', () => {
  it('sends nothing when the settings read fails', async () => {
    vi.spyOn(api, 'settings').mockRejectedValue(new Error('no reply'));
    const put = vi.spyOn(api, 'updateSettings').mockResolvedValue({});
    await expect(saveRackSettings({ window: { start: '06:00', end: '09:00' } })).rejects.toThrow('no reply');
    expect(put).not.toHaveBeenCalled();
  });
  it('saves a window on a unit that has never stored automation, as off', async () => {
    vi.spyOn(api, 'settings').mockResolvedValue({ settings: {} });
    const put = vi.spyOn(api, 'updateSettings').mockResolvedValue({});
    await saveRackSettings({ window: { start: '06:00', end: '09:00' } });
    expect(put).toHaveBeenCalledWith({ automation: { enabled: false, watering_window: { start: '06:00', end: '09:00' } } });
  });
  it('merges the cutoff into the stored safety settings', async () => {
    vi.spyOn(api, 'settings').mockResolvedValue({ settings: { safety: { pump_max_runtime_seconds: 1860, min_reservoir_level: 20 } } });
    const put = vi.spyOn(api, 'updateSettings').mockResolvedValue({});
    await saveRackSettings({ reservoirCutoff: 30 });
    expect(put).toHaveBeenCalledWith({ safety: { pump_max_runtime_seconds: 1860, min_reservoir_level: 30 } });
  });
  it('keeps the stored timezone and days when saving a schedule', async () => {
    vi.spyOn(api, 'lightingSchedule').mockResolvedValue(sched);
    const put = vi.spyOn(api, 'updateLightingSchedule').mockResolvedValue({});
    await saveRackSettings({ lights: { enabled: false, on: '06:00', off: '18:00' } });
    expect(put).toHaveBeenCalledWith({ enabled: false, timezone: 'America/Denver', on_time: '06:00', off_time: '18:00', days: ['mon'] });
  });
});
