// The values stored in GET /settings, read into the shapes the screens and
// the Controls tab edit, and a species profile's settings in and out of the
// assign modal's fields.
import { RESERVOIR_CUTOFF_DEFAULT } from './adapter.js';

// GET /settings returns each value as raw JSON, which arrives here already
// parsed; a stringified value is tolerated too.
function settingValue(settingsResp, key) {
  const v = settingsResp && settingsResp.settings ? settingsResp.settings[key] : null;
  if (v == null) return null;
  try { return typeof v === 'string' ? JSON.parse(v) : v; } catch { return null; }
}

// The maintenance switch from GET /settings.
export function buildMaintenance(settingsResp) {
  const obj = settingValue(settingsResp, 'maintenance');
  return !!(obj && obj.active);
}

// The watering automation switch and its optional morning window. A missing
// or malformed value reads as off, as it does in the daemon.
export function buildAutomation(settingsResp) {
  const obj = settingValue(settingsResp, 'automation');
  if (!obj) return { enabled: false, window: null };
  const w = obj.watering_window && obj.watering_window.start && obj.watering_window.end
    ? { start: obj.watering_window.start, end: obj.watering_window.end } : null;
  return { enabled: !!obj.enabled, window: w };
}

// A species profile's settings in the assign modal's field names. Only the
// fields the profile sets are returned; applying it leaves the rest alone.
export function buildProfileFields(settings) {
  const s = settings || {};
  const m = s.moisture || {};
  const out = {};
  if (m.trigger_below != null) out.lo = Math.round(m.trigger_below);
  if (m.recovered_above != null) out.hi = Math.round(m.recovered_above);
  if (m.run_duration_seconds != null) out.durMin = Math.max(1, Math.round(m.run_duration_seconds / 60));
  if (m.drain_seconds != null) out.drainMin = Math.max(0, Math.round(m.drain_seconds / 60));
  if (m.purge_delay_seconds != null) out.purgeAfterMin = Math.max(0, Math.round(m.purge_delay_seconds / 60));
  if (m.purge_seconds != null) out.purgeSec = Math.max(0, Math.round(m.purge_seconds));
  if (m.minimum_interval_minutes != null) out.minIntervalMin = m.minimum_interval_minutes;
  if (m.max_cycles_per_day != null) out.maxCycles = m.max_cycles_per_day;
  if (s.ec) { out.ecLo = s.ec.min; out.ecHi = s.ec.max; }
  if (s.temp) { out.tempLo = s.temp.min; out.tempHi = s.temp.max; }
  return out;
}

// The assign modal's fields as a species profile's stored settings.
export function profileSettings(f) {
  return {
    moisture: {
      trigger_below: f.lo, recovered_above: f.hi, run_duration_seconds: f.durMin * 60, drain_seconds: f.drainMin * 60,
      purge_delay_seconds: f.purgeAfterMin * 60, purge_seconds: f.purgeSec,
      minimum_interval_minutes: f.minIntervalMin, max_cycles_per_day: f.maxCycles,
    },
    ec: { min: f.ecLo, max: f.ecHi },
    temp: { min: f.tempLo, max: f.tempHi },
  };
}

// The stored safety settings from GET /settings, or null when absent.
export function buildStoredSafety(settingsResp) {
  const obj = settingValue(settingsResp, 'safety');
  return obj && typeof obj === 'object' ? obj : null;
}

// The reservoir cutoff as stored in the settings (the value the Controls tab
// edits), and the stored safety object with a new cutoff merged in.
export function buildStoredReservoirCutoff(settingsResp) {
  const safety = buildStoredSafety(settingsResp);
  return (safety ? safety.min_reservoir_level : null) ?? RESERVOIR_CUTOFF_DEFAULT;
}
export const withReservoirCutoff = (safety, cutoff) => ({ ...safety, min_reservoir_level: cutoff });

// A lighting or fan schedule as the Controls tab edits it.
export function buildSchedule(sch) {
  return sch ? { enabled: !!sch.enabled, on: sch.on_time, off: sch.off_time, timezone: sch.timezone, days: sch.days } : null;
}
