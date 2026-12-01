// The alerts the dashboard shows, built from the hook state, and which
// acknowledgements are still worth keeping.
import { fmtClock } from '../common/time.js';
import { SHELF } from '../common/status.js';
import { RESERVOIR_CUTOFF_DEFAULT } from './adapter.js';

// One alert row for a relay held off its schedule: what, which way, from
// which screen, since when, and when (if ever) it lets go on its own.
function overrideAlert(id, what, o, clock) {
  if (!o) return [];
  const where = o.actor === 'manual_touch' ? ' from the rack panel' : o.actor === 'manual_web' ? ' from the dashboard' : '';
  const since = o.since && fmtClock(o.since) ? ` since ${fmtClock(o.since)}` : '';
  const ends = o.until && fmtClock(o.until) ? `Back to schedule at ${fmtClock(o.until)}.` : 'Stays that way until switched to Auto.';
  return [{ id, ts: clock, shelf: '—', kind: 'Manual Override', sev: 'var(--ochre)', prio: 'ATTENTION',
    msg: `${what} forced ${o.mode}${where}${since}. ${ends}` }];
}

/**
 * Every alert the dashboard shows, from the hook state: shelf problems, the
 * reservoir (low, or its sensor offline, never a low reading from a stale
 * probe), and any relay forced off its schedule.
 *
 * @typedef {Object} Alert
 * @property {string} id     stable while the condition lasts ('D02', 'RES', 'OVL')
 * @property {string} ts     'HH:MM' it was seen
 * @property {string} shelf  the shelf number, or '—'
 * @property {string} kind   'Dry', 'Sensor Fault', 'Reservoir Low', 'Manual Override', ...
 * @property {string} sev    colour
 * @property {string} prio   'ACTION REQUIRED' | 'ATTENTION'
 * @property {string} msg
 *
 * @returns {Alert[]}
 */
export function buildAlerts({ shelves, reservoir, reservoirOnline, reservoirCutoff = RESERVOIR_CUTOFF_DEFAULT, clock, rack, ready = true }) {
  const { lightOverride = null, fanOverride = null } = rack || {};
  const out = [];
  shelves.forEach((s) => {
    if (!s.active) return;
    if (s.status === SHELF.SENSOR_FAULT) out.push({ id: 'F' + s.n, ts: clock, shelf: s.n, kind: 'Sensor Fault', sev: 'var(--oxblood)', prio: 'ACTION REQUIRED', msg: `Shelf ${s.n} moisture probe not reporting.` });
    else if (s.status === SHELF.DRY) out.push({ id: 'D' + s.n, ts: clock, shelf: s.n, kind: 'Dry', sev: 'var(--ochre)', prio: 'ACTION REQUIRED', msg: `Shelf ${s.n} below its target band.` });
    else if (s.status === SHELF.MONITORING) out.push({ id: 'M' + s.n, ts: clock, shelf: s.n, kind: 'Monitoring', sev: 'var(--ochre)', prio: 'ATTENTION', msg: `Shelf ${s.n} drifting toward the low band.` });
  });
  if (reservoirOnline) {
    if (reservoir <= reservoirCutoff) out.push({ id: 'RES', ts: clock, shelf: '—', kind: 'Reservoir Low', sev: 'var(--oxblood)', prio: 'ACTION REQUIRED', msg: `Reservoir at ${reservoir}% — refill soon.` });
  } else if (ready) {
    out.push({ id: 'RESOFF', ts: clock, shelf: '—', kind: 'Sensor Fault', sev: 'var(--oxblood)', prio: 'ACTION REQUIRED', msg: 'Reservoir level sensor not reporting — refill guard is blind.' });
  }
  // A forced relay is said out loud, not only on the screen that forced it.
  return out
    .concat(overrideAlert('OVL', 'Lights', lightOverride, clock))
    .concat(overrideAlert('OVF', 'Fans', fanOverride, clock));
}

// The acknowledgements still worth keeping: those whose alert is still up.
// Once a condition clears its acknowledgement is forgotten, so the next dry
// spell alerts again. Returns `acked` itself when nothing changed.
export function pruneAcks(acked, liveIds) {
  const keep = {};
  for (const id of liveIds) if (id && acked[id]) keep[id] = true;
  return Object.keys(keep).length === Object.keys(acked).length ? acked : keep;
}
