// The alerts the page works out for itself from the live state, worded
// plainly. Ids match the old dashboard's, so an acknowledgement means the
// same thing it did: it covers the alert that was showing, and is forgotten
// once that condition clears (App keeps the acknowledged set).

const hhmm = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }); };

function overrideAlert(id, what, o) {
  if (!o) return [];
  const where = o.actor === 'manual_touch' ? ' from the rack screen' : o.actor === 'manual_web' ? ' from the website' : '';
  const since = o.since && hhmm(o.since) ? ` since ${hhmm(o.since)}` : '';
  const ends = o.until && hhmm(o.until) ? `They go back to the schedule at ${hhmm(o.until)}.` : 'They stay that way until someone sets them back to the schedule.';
  return [{ id, tone: 'warn', kind: 'Held by hand', shelf: '', text: `${what} switched ${o.mode} by hand${where}${since}. ${ends}` }];
}

export function deriveAlerts(state) {
  const out = [];
  if (!state || !state.ready) return out;
  (state.shelves || []).forEach((s) => {
    if (!s.active) return;
    const n = 'Shelf ' + s.n;
    if (s.status === 'Sensor Fault') out.push({ id: 'F' + s.n, tone: 'bad', kind: 'Probe not reporting', shelf: s.n, text: `${n}'s soil probe has stopped reporting.` });
    else if (s.status === 'Dry') out.push({ id: 'D' + s.n, tone: 'bad', kind: 'Dry', shelf: s.n, text: `${n} is below its watering mark (${s.moisture}%, waters under ${s.lo}%).` });
    else if (s.status === 'Monitoring') out.push({ id: 'M' + s.n, tone: 'warn', kind: 'Drying', shelf: s.n, text: `${n} is drying toward its watering mark.` });
  });
  const floor = state.reservoirCutoff;
  if (state.reservoirOnline && state.reservoir <= floor) {
    out.push({ id: 'RES', tone: 'bad', kind: 'Reservoir low', shelf: '', text: `The reservoir is at ${state.reservoir}%. The pump stops under ${floor}%, so refill soon.` });
  }
  // A stale level probe is not "low": it is blind, and says so.
  if (!state.reservoirOnline) {
    out.push({ id: 'RESOFF', tone: 'bad', kind: 'Reservoir sensor offline', shelf: '', text: 'The reservoir level sensor is not reporting, so the refill guard cannot see the water.' });
  }
  const rack = state.rack || {};
  return out.concat(overrideAlert('OVL', 'Lights', rack.lightOverride), overrideAlert('OVF', 'Fans', rack.fanOverride));
}
