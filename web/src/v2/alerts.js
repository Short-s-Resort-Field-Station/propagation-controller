// The alerts the page works out for itself from the live state, in the old
// dashboard's words (live/alerts.js until 2026-12-04). Ids match the old dashboard's, so an acknowledgement means the
// same thing it did: it covers the alert that was showing, and is forgotten
// once that condition clears (App keeps the acknowledged set).

const hhmm = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }); };

function overrideAlert(id, what, o) {
  if (!o) return [];
  const where = o.actor === 'manual_touch' ? ' from the rack panel' : o.actor === 'manual_web' ? ' from the dashboard' : '';
  const since = o.since && hhmm(o.since) ? ` since ${hhmm(o.since)}` : '';
  const ends = o.until && hhmm(o.until) ? `Back to schedule at ${hhmm(o.until)}.` : 'Stays that way until switched to Auto.';
  return [{ id, tone: 'warn', kind: 'Manual Override', shelf: '', text: `${what} forced ${o.mode}${where}${since}. ${ends}` }];
}

export function deriveAlerts(state) {
  const out = [];
  if (!state || !state.ready) return out;
  (state.shelves || []).forEach((s) => {
    if (!s.active) return;
    const n = 'Shelf ' + s.n;
    if (s.status === 'Sensor Fault') out.push({ id: 'F' + s.n, tone: 'bad', kind: 'Sensor Fault', shelf: s.n, text: `${n} moisture probe not reporting.` });
    else if (s.status === 'Dry') out.push({ id: 'D' + s.n, tone: 'bad', kind: 'Dry', shelf: s.n, text: `${n} below its target band.` });
    else if (s.status === 'Monitoring') out.push({ id: 'M' + s.n, tone: 'warn', kind: 'Monitoring', shelf: s.n, text: `${n} drifting toward the low band.` });
  });
  const floor = state.reservoirCutoff;
  if (state.reservoirOnline && state.reservoir <= floor) {
    out.push({ id: 'RES', tone: 'bad', kind: 'Reservoir Low', shelf: '', text: `Reservoir at ${state.reservoir}%. Refill soon.` });
  }
  // A stale level probe is not "low": it is blind, and says so.
  if (!state.reservoirOnline) {
    out.push({ id: 'RESOFF', tone: 'bad', kind: 'Sensor Fault', shelf: '', text: 'Reservoir level sensor not reporting. The refill guard is blind.' });
  }
  const rack = state.rack || {};
  return out.concat(overrideAlert('OVL', 'Lights', rack.lightOverride), overrideAlert('OVF', 'Fans', rack.fanOverride));
}
