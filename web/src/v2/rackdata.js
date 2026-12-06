// Rack-wide settings: the lights and fans schedules and the settings keys
// (automation, safety). Read on demand by the Rack screen and Rack settings;
// every write reads the current value first so it never resets a field it
// does not show (the 2026-11-15 review rule carried over from controls.jsx).
import React from 'react';

export const DAYS = [['mon', 'M', 'Monday'], ['tue', 'T', 'Tuesday'], ['wed', 'W', 'Wednesday'], ['thu', 'T', 'Thursday'], ['fri', 'F', 'Friday'], ['sat', 'S', 'Saturday'], ['sun', 'S', 'Sunday']];
export const TIMEZONES = [
  ['America/Chicago', 'Central (Chicago)'], ['America/Denver', 'Mountain (Denver)'], ['America/Phoenix', 'Arizona (Phoenix)'],
  ['America/Los_Angeles', 'Pacific (Los Angeles)'], ['America/New_York', 'Eastern (New York)'], ['UTC', 'UTC'],
];
export const validHHMM = (v) => /^\d\d:\d\d$/.test(v || '');

export function useRackConfig(svc) {
  const [cfg, setCfg] = React.useState(null);
  const alive = React.useRef(true);
  const load = React.useCallback(() => Promise.all([
    svc.lightingSchedule().catch(() => null),
    svc.fansSchedule().catch(() => null),
    svc.settings().catch(() => null),
  ]).then(([lights, fans, s]) => {
    if (!alive.current) return;
    setCfg({ lights, fans, settings: s && s.settings ? s.settings : null, settingsFailed: !s });
  }), [svc]);
  React.useEffect(() => { alive.current = true; load(); return () => { alive.current = false; }; }, [load]);
  return [cfg, load];
}

// Write one schedule, keeping whatever the patch does not name.
export async function saveSchedule(svc, which, patch) {
  const get = which === 'lights' ? svc.lightingSchedule : svc.fansSchedule;
  const put = which === 'lights' ? svc.updateLightingSchedule : svc.updateFansSchedule;
  const cur = await get().catch(() => null);
  const next = {
    enabled: cur ? !!cur.enabled : true,
    timezone: (cur && cur.timezone) || 'America/Chicago',
    on_time: cur ? cur.on_time : '07:30',
    off_time: cur ? cur.off_time : '17:00',
    days: (cur && cur.days) || [],
    ...patch,
  };
  if (!validHHMM(next.on_time) || !validHHMM(next.off_time)) throw new Error('Times must be set as hours and minutes.');
  if (next.on_time === next.off_time) throw new Error('On and off cannot be the same time.');
  return put(next);
}

// The watering window ({start,end}, or blank for any time) and the
// reservoir cutoff. A failed read throws: nothing is written from a guess.
export async function saveRackSettings(svc, { window, minReservoir }) {
  const settings = await svc.settings();
  const body = {};
  if (window !== undefined) {
    if (!settings.settings) throw new Error('current automation settings unavailable; nothing saved');
    const auto = settings.settings.automation || { enabled: false };
    body.automation = { enabled: !!auto.enabled, watering_window: window || { start: '', end: '' } };
  }
  if (minReservoir !== undefined) {
    const safety = (settings.settings || {}).safety;
    if (!safety) throw new Error('current safety settings unavailable; nothing saved');
    body.safety = { ...safety, min_reservoir_level: minReservoir };
  }
  return svc.updateSettings(body);
}

// Is `h` (hours, 0-24) inside an on-off span that may cross midnight?
export function inSpan(h, on, off) {
  if (on == null || off == null) return false;
  return on < off ? h >= on && h < off : h >= on || h < off;
}
export function todayIn(days) {
  if (!days || !days.length) return true;
  const k = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat'][new Date().getDay()];
  return days.map((d) => String(d).toLowerCase()).includes(k);
}
