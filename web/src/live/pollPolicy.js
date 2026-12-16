// pollPolicy: how often the page may ask the controller for a full snapshot.
//
// On the unit's own screen and on the local network a refresh costs nothing.
// Through the public address every request passes a Cloudflare Worker with a
// daily allowance shared with other sites, and a tab left open in the
// background once spent all of it. So: a hidden page never refreshes, and a
// page reached through the public address refreshes at a slower pace.

const LOCAL_MS = { fast: 2500, slow: 15000, minGap: 0 };
const REMOTE_MS = { fast: 15000, slow: 60000, minGap: 15000 };

// True for the kiosk, a LAN address or a .local name; false for anything that
// looks like a public hostname.
export function isLocalHost(hostname) {
  const h = String(hostname || '').toLowerCase().replace(/^\[|\]$/g, '');
  if (!h || h === 'localhost' || h === '::1' || h.endsWith('.local') || h.endsWith('.localhost')) return true;
  if (!h.includes('.') && !h.includes(':')) return true; // a bare name such as "piconium"
  if (/^(fe80|f[cd][0-9a-f]{2}):/.test(h)) return true;  // link-local and private IPv6
  const m = h.match(/^(\d+)\.(\d+)\.\d+\.\d+$/);
  if (!m) return false;
  const a = Number(m[1]);
  const b = Number(m[2]);
  return a === 10 || a === 127 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31)
    || (a === 169 && b === 254) || (a === 100 && b >= 64 && b <= 127);
}

// The intervals for a page served from `hostname`:
//   fast    between polls while the event stream is down
//   slow    between polls while the event stream is up
//   minGap  the least time between refreshes that a pushed event may cause
export function pollPolicy(hostname) {
  return isLocalHost(hostname) ? LOCAL_MS : REMOTE_MS;
}

// Milliseconds until the next poll is due; 0 means now. Never due while hidden.
export function pollWait({ policy, sseUp, hidden, sinceLast }) {
  if (hidden) return Infinity;
  const due = sseUp ? policy.slow : policy.fast;
  return Math.max(0, due - sinceLast);
}

// Milliseconds to wait before a pushed event refreshes the page, or null when
// the push is ignored (hidden page; it catches up when it is shown again).
export function pushWait({ policy, hidden, sinceLast, debounce }) {
  if (hidden) return null;
  return Math.max(debounce, policy.minGap - sinceLast);
}
