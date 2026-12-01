// Status colours, safety wording and reservoir constants shared by the
// dashboard and the rack faces. The status names themselves are in
// common/status.js.
import { SHELF, RACK } from '../common/status.js';

// Per status: the instrument colour (col), the paper ink colour (inkCol), the
// rack-face colour (lcd) and the severity word. Calm, institutional, muted.
// --rack-accent is the rack face's sage (the same value as --sage-l).
export const STATUS = {
  [SHELF.HEALTHY]:      { col:'var(--i-sage)',    inkCol:'var(--sage-deep)',  lcd:'var(--rack-accent)',    sev:'NORMAL' },
  [SHELF.MONITORING]:   { col:'var(--i-ochre)',   inkCol:'var(--ochre-deep)', lcd:'var(--ochre-l)',   sev:'ATTENTION' },
  [SHELF.WATERING]:     { col:'var(--i-river)',   inkCol:'var(--river-deep)', lcd:'var(--river-l)',   sev:'NORMAL' },
  // Valve open, pump off, the tray draining back.
  [SHELF.DRAINING]:     { col:'var(--i-river)',   inkCol:'var(--river-deep)', lcd:'var(--river-l)',   sev:'NORMAL' },
  // Waiting in the one-shelf-at-a-time queue behind another cycle.
  [SHELF.QUEUED]:       { col:'var(--i-river)',   inkCol:'var(--river-deep)', lcd:'var(--river-l)',   sev:'WAITING' },
  [SHELF.DRY]:          { col:'var(--i-ochre)',   inkCol:'var(--ochre-deep)', lcd:'var(--ochre-l)',   sev:'ACTION REQUIRED' },
  [SHELF.SENSOR_FAULT]: { col:'var(--i-oxblood)', inkCol:'var(--oxblood)',    lcd:'var(--oxblood-l)', sev:'ACTION REQUIRED' },
  [SHELF.INACTIVE]:     { col:'var(--lcd-faint)', inkCol:'var(--char)',       lcd:'var(--sfaint)',    sev:'—' },
  // Automation suspended for rack work.
  [SHELF.MAINTENANCE]:  { col:'var(--i-ochre)',   inkCol:'var(--ochre-deep)', lcd:'var(--ochre-l)',   sev:'PAUSED' },
  // Assigned but paused.
  [SHELF.DISABLED]:     { col:'var(--lcd-faint)', inkCol:'var(--char)',       lcd:'var(--sfaint)',    sev:'DISABLED' },
  // A safety lockout.
  [SHELF.LOCKED_OUT]:   { col:'var(--i-oxblood)', inkCol:'var(--oxblood)',    lcd:'var(--oxblood-l)', sev:'ACTION REQUIRED' },
  [SHELF.VACANT]:       { col:'var(--lcd-faint)', inkCol:'var(--char)',       lcd:'var(--sfaint)',    sev:'—' },
};

// Per rack status: instrument colour, paper ink, and the rack-face colour.
export const RACK_STATUS = {
  [RACK.OPERATIONAL]: { col:'var(--i-sage)',    ink:'var(--sage-deep)',  lcd:'var(--rack-accent)' },
  [RACK.WATERING]:    { col:'var(--i-river)',   ink:'var(--river-deep)', lcd:'var(--river-l)' },
  [RACK.DRAINING]:    { col:'var(--i-river)',   ink:'var(--river-deep)', lcd:'var(--river-l)' },
  [RACK.FAULT]:       { col:'var(--i-oxblood)', ink:'var(--oxblood)',    lcd:'var(--oxblood-l)' },
  [RACK.MAINTENANCE]: { col:'var(--i-ochre)',   ink:'var(--ochre-deep)', lcd:'var(--ochre-l)' },
  // The pump locked out by the safety supervisor.
  [RACK.LOCKED_OUT]:  { col:'var(--i-oxblood)', ink:'var(--oxblood)',    lcd:'var(--oxblood-l)' },
};

// The rack-face colour for a shelf status; unknown statuses read faint.
export const lcdColor = (status) => (STATUS[status] ? STATUS[status].lcd : 'var(--sfaint)');

// ---- safety wording ----
// A list of lockout keys as words ("pump max runtime, reservoir low").
export const lockoutWords = (keys) => keys.join(', ').replace(/_/g, ' ');

// Why a latched pump lockout latched, for the reset prompt.
export const latchWhy = (latched) => (latched.includes('pump_no_flow')
  ? 'It latched because the pump ran for a minute and the reservoir level did not go down.'
  : 'It latched because the pump ran past its limit.');

// ---- reservoir ----
// A 5-gallon bucket, 13 in full. EST_DAILY_L is a placeholder consumption
// estimate until pump flow is calibrated on the real hardware.
export const TANK_L = 18.9;
export const EST_DAILY_L = 4;
export const tankLiters = (pct) => Math.round((pct / 100) * TANK_L * 10) / 10;
export const tankDays = (pct) => Math.max(0, Math.round(tankLiters(pct) / EST_DAILY_L));
