// Rack-wide settings the Controls tab edits: the lighting and fan schedules,
// the watering window and the reservoir cutoff. Both functions read the
// current values first and never fall back to defaults: a failed read
// rejects, so nothing is shown or saved that the controller did not say.
import { api } from './api.js';
import { buildAutomation, buildSchedule, buildStoredSafety, buildStoredReservoirCutoff, withReservoirCutoff } from './storedSettings.js';

const DEFAULT_TIMEZONE = 'America/Chicago';

// The settings as the Controls tab shows them. Rejects if any read fails.
export async function loadRackSettings() {
  const [lights, fans, settings] = await Promise.all([
    api.lightingSchedule(), api.fansSchedule(), api.settings(),
  ]);
  return {
    lights: buildSchedule(lights),
    fans: buildSchedule(fans),
    window: buildAutomation(settings).window,
    reservoirCutoff: buildStoredReservoirCutoff(settings),
  };
}

// Saves whichever of { lights, fans, window, reservoirCutoff } is given.
// Schedules keep the stored timezone and days; the automation and safety
// settings are merged into what is stored, never rebuilt from defaults.
export async function saveRackSettings({ lights, fans, window, reservoirCutoff }) {
  const putSchedule = async (get, set, v) => {
    const cur = await get();
    await set({ enabled: v.enabled, timezone: (cur && cur.timezone) || DEFAULT_TIMEZONE, on_time: v.on, off_time: v.off, days: (cur && cur.days) || [] });
  };
  if (lights) await putSchedule(api.lightingSchedule, api.updateLightingSchedule, lights);
  if (fans) await putSchedule(api.fansSchedule, api.updateFansSchedule, fans);
  if (window === undefined && reservoirCutoff === undefined) return;

  const settings = await api.settings();
  if (!settings || !settings.settings) throw new Error('current settings unavailable; nothing saved');
  const body = {};
  if (window !== undefined) {
    // A unit that has never had automation toggled has no "automation" key
    // yet: that is "off", not an error.
    body.automation = { enabled: buildAutomation(settings).enabled, watering_window: window };
  }
  if (reservoirCutoff !== undefined) {
    const safety = buildStoredSafety(settings);
    if (!safety) throw new Error('current safety settings unavailable; nothing saved');
    body.safety = withReservoirCutoff(safety, reservoirCutoff);
  }
  await api.updateSettings(body);
}
