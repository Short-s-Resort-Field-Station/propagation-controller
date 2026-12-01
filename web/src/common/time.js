// Clock and date formatting shared by the live layer and the design surfaces.
// Every formatter takes a Date, an ISO string or epoch milliseconds, and
// returns '' for a value that is not a date.

export const pad2 = (n) => String(n).padStart(2, '0');

const toDate = (x) => (x instanceof Date ? x : new Date(x));

// 'HH:MM' on the viewer's clock.
export function fmtClock(x = new Date()) {
  const d = toDate(x);
  return isNaN(d) ? '' : pad2(d.getHours()) + ':' + pad2(d.getMinutes());
}

// 'MM/DD/YY'.
export function fmtDate(x = new Date()) {
  const d = toDate(x);
  return isNaN(d) ? '' : `${pad2(d.getMonth() + 1)}/${pad2(d.getDate())}/${String(d.getFullYear()).slice(2)}`;
}

// 'MM / DD / YY', the spaced form the rack face prints under "Day".
export function fmtDay(x = new Date()) {
  const s = fmtDate(x);
  return s ? s.replace(/\//g, ' / ') : '';
}

// 'HH:00', the hour a time falls in.
export function fmtHour(x) {
  const d = toDate(x);
  return isNaN(d) ? '' : pad2(d.getHours()) + ':00';
}

// 'Nov 28' in the viewer's locale.
export function fmtMonthDay(x) {
  const d = toDate(x);
  return isNaN(d) ? '' : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
}

// 'Nov 28 14:05'.
export function fmtDateClock(x) {
  const d = toDate(x);
  return isNaN(d) ? '' : fmtMonthDay(d) + ' ' + fmtClock(d);
}

// '14:05' today, 'Nov 28 14:05' on another day.
export function fmtDayClock(x) {
  const d = toDate(x);
  if (isNaN(d)) return '';
  return d.toDateString() === new Date().toDateString() ? fmtClock(d) : fmtDateClock(d);
}

// 'MM/DD/YY HH:MM', an event-log timestamp.
export function fmtStamp(x) {
  const s = fmtDate(x);
  return s ? s + ' ' + fmtClock(x) : '';
}

// The history windows the Environmental tab and the event history offer.
// `interval` is the readings bucket the charts ask the daemon for.
export const PERIODS = {
  '24 Hours': { hours: 24, interval: '5m' },
  '7 Days': { hours: 168, interval: 'hour' },
  '30 Days': { hours: 720, interval: 'hour' },
  'Season': { hours: 2160, interval: 'hour' },
};
export const PERIOD_NAMES = Object.keys(PERIODS);
export const DEFAULT_PERIOD = '7 Days';
