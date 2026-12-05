// Thin REST client for the propagationd API (spec §15).

// The app is served under /propagate/ (public reverse proxy and the Go server's
// mirror mount), so every API call carries the prefix too.
export const BASE = '/propagate/api/v1';

// A wedged daemon or a black-holed Wi-Fi path must not leave fetches pending
// forever. Through the Cloudflare tunnel a round trip can take 1.5 s, and the
// Environmental charts pull nine series, so polls and mutations get 8 s and
// chart series 20 s.
const GET_TIMEOUT_MS = 8000;
const MUTATION_TIMEOUT_MS = 8000;
const SERIES_TIMEOUT_MS = 20000;

// The dashboard registers a handler here so any 401 (expired cookie, revoked
// account) clears its session and reopens sign-in. Login itself is exempt: a
// wrong password is a 401 too, and the sign-in modal shows it.
// Returns an unsubscribe that clears only this handler.
let unauthorizedHandler = null;
export function onUnauthorized(fn) {
  unauthorizedHandler = fn;
  return () => { if (unauthorizedHandler === fn) unauthorizedHandler = null; };
}

function withTimeout(opts) {
  const o = opts ? { ...opts } : {};
  if (!o.signal && typeof AbortSignal !== 'undefined' && AbortSignal.timeout) {
    const isGet = !o.method || o.method === 'GET';
    o.signal = AbortSignal.timeout(isGet ? GET_TIMEOUT_MS : MUTATION_TIMEOUT_MS);
  }
  return o;
}

// The one request path. Resolves to the parsed body, or null for a 204 (a
// DELETE with nothing to say); rejects with an Error carrying `status`.
export async function req(path, opts) {
  let res;
  try {
    res = await fetch(BASE + path, withTimeout(opts));
  } catch (e) {
    // AbortError (timeout) and network failures surface as one plain message.
    throw new Error(e && e.name === 'TimeoutError' ? 'no reply from the controller — check the status before retrying' : (e && e.message) || 'network error');
  }
  if (!res.ok) {
    let msg = res.statusText;
    try { msg = (await res.json()).error || msg; } catch { /* keep statusText */ }
    if (res.status === 401 && unauthorizedHandler && path !== '/auth/login') {
      try { unauthorizedHandler(msg); } catch { /* never mask the real error */ }
    }
    const err = new Error(msg);
    err.status = res.status;
    throw err;
  }
  return res.status === 204 ? null : res.json();
}

// A request with a JSON body.
const send = (method, path, body) => req(path, {
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body || {}),
});
export const post = (path, body) => send('POST', path, body);
export const put = (path, body) => send('PUT', path, body);
const patch = (path, body) => send('PATCH', path, body);
export const del = (path, body) => (body === undefined ? req(path, { method: 'DELETE' }) : send('DELETE', path, body));

// Every caller-supplied path segment is encoded.
const seg = encodeURIComponent;

export const api = {
  session: () => req('/auth/session'),
  login: (username, password) => post('/auth/login', { username, password }),
  logout: () => post('/auth/logout'),
  setup: (username, password) => post('/auth/setup', { username, password }),
  listUsers: () => req('/users'),
  createUser: (username, password, role) => post('/users', { username, password, role }),
  updateUser: (username, body) => patch(`/users/${seg(username)}`, body),
  removeUser: (username) => del(`/users/${seg(username)}`),

  health: () => req('/health'),
  // Propagation batches and their dated log.
  batches: () => req('/batches'),
  batch: (id) => req(`/batches/${seg(id)}`),
  createBatch: (body) => post('/batches', body),
  updateBatch: (id, body) => patch(`/batches/${seg(id)}`, body),
  logBatch: (id, body) => post(`/batches/${seg(id)}/log`, body),
  // Removing a batch for good is a Steward's call; the daemon answers 204.
  removeBatch: (id) => del(`/batches/${seg(id)}`),
  // The control box itself: network, signal, build, uptime. Signed-in only.
  box: () => req('/system/box'),
  // Add-ons (docs/ADDONS.md): each with its title, its tab module's path
  // and whether it answered its health check lately.
  addons: () => req('/addons'),
  zones: () => req('/irrigation/zones'),
  sensors: () => req('/sensors'),
  lighting: () => req('/lighting/status'),
  relays: () => req('/relays'),
  events: (limit = 8) => req(`/events?limit=${limit}`),
  // The unit's event log from a start time; the daemon caps a page at 500
  // rows, newest first.
  eventsSince: (fromISO, limit = 500) => req(`/events?limit=${limit}&from=${seg(fromISO)}`),
  safety: () => req('/safety/status'),
  species: () => req('/species'),
  // Species profiles: saved settings per species and propagation stage.
  speciesProfiles: (speciesId) => req('/species-profiles' + (speciesId ? `?species=${seg(speciesId)}` : '')),
  createProfile: (body) => post('/species-profiles', body),
  updateProfile: (id, body) => put(`/species-profiles/${seg(id)}`, body),
  removeProfile: (id) => del(`/species-profiles/${seg(id)}`),
  cycles: (limit = 50) => req(`/irrigation/cycles?limit=${limit}`),
  moistureControl: (zoneKey) => req(`/irrigation/zones/${seg(zoneKey)}/moisture-control`),
  // Web Push: this browser's subscription and its switches.
  pushVapid: () => req('/push/vapid'),
  pushLookup: (endpoint) => post('/push/subscriptions/lookup', { endpoint }),
  pushUpsert: (body) => put('/push/subscriptions', body),
  pushRemove: (endpoint) => del('/push/subscriptions', { endpoint }),
  pushTest: (endpoint) => post('/push/subscriptions/test', { endpoint }),
  readings: (sensorKey, limit = 500) => req(`/sensors/${seg(sensorKey)}/readings?limit=${limit}`),
  // Timeline series: interval "hour" = stored hourly aggregates (the limit
  // covers a season), or a bucket width like "5m" for the 24-hour view.
  series: (sensorKey, fromISO, interval = 'hour') =>
    req(`/sensors/${seg(sensorKey)}/readings?interval=${seg(interval)}&from=${seg(fromISO)}&limit=2400`,
      typeof AbortSignal !== 'undefined' && AbortSignal.timeout ? { signal: AbortSignal.timeout(SERIES_TIMEOUT_MS) } : undefined),
  lightingSchedule: () => req('/lighting/schedule'),
  settings: () => req('/settings'),
  updateSettings: (body) => put('/settings', body),
  // Maintenance: system-wide suspend of irrigation automation.
  setMaintenance: (active) => put('/settings', { maintenance: { active } }),

  runZone: (zoneKey, actor) => post(`/irrigation/zones/${seg(zoneKey)}/run`, { actor, reason: 'water now' }),
  drainZone: (zoneKey, actor) => post(`/irrigation/zones/${seg(zoneKey)}/drain`, { actor, reason: 'drain tray' }),
  // Hand purge: the same valve-open, pump-off run as Drain, but for the
  // shelf's purge_seconds; the backend tags it "purge" in history.
  purgeZone: (zoneKey, actor) => post(`/irrigation/zones/${seg(zoneKey)}/drain`, { actor, purge: true, reason: 'purge tray' }),
  stopZone: (zoneKey, actor) => post(`/irrigation/zones/${seg(zoneKey)}/stop`, { actor }),
  updateZone: (zoneKey, body) => patch(`/irrigation/zones/${seg(zoneKey)}`, body),
  updateMoistureControl: (zoneKey, body) => put(`/irrigation/zones/${seg(zoneKey)}/moisture-control`, body),
  // mode: on | off | auto. expiresMinutes > 0 makes an on/off override lapse
  // back to the schedule on its own; 0 or undefined holds it until cleared.
  lightingSet: (mode, actor, expiresMinutes) => post(`/lighting/${seg(mode)}`,
    expiresMinutes > 0 ? { actor, expires_minutes: expiresMinutes } : { actor }),
  updateLightingSchedule: (sch) => put('/lighting/schedule', sch),
  // Circulation fans: the lighting scheduler bound to the fan relay, with the
  // same shapes as /lighting/*.
  fans: () => req('/fans/status'),
  fansSchedule: () => req('/fans/schedule'),
  updateFansSchedule: (sch) => put('/fans/schedule', sch),
  fansSet: (mode, actor, expiresMinutes) => post(`/fans/${seg(mode)}`,
    expiresMinutes > 0 ? { actor, expires_minutes: expiresMinutes } : { actor }),
  setRelay: (channel, state, actor, reason) => post(`/relays/${seg(channel)}/set`, { state, actor, reason }),
  emergencyStop: (actor) => post('/safety/emergency-stop', { actor }),
  // Hidden touch-screen power-down: stops cycles, relays off, then the OS halts.
  shutdown: (actor) => post('/system/shutdown', { actor, reason: 'shutdown from the screen' }),
  safetyReset: (actor) => post('/safety/reset', { actor }),
  // Clear one latched lockout (Steward). Lockouts that track a live
  // condition, like a low reservoir, refuse with 409 and clear themselves.
  clearLockout: (key, actor) => post(`/safety/lockouts/${seg(key)}/clear`, { actor }),
};

// Downloads the browser fetches by itself (a link, not a call): the two sheets
// of the batch format. Checked against the route table by the contract test.
export const EXPORT_PATHS = { batches: '/export/batches.csv', log: '/export/batch-log.csv' };
export const exportUrl = (which) => BASE + EXPORT_PATHS[which];
// The server-sent event stream useUnitState listens to. Checked by the
// contract test like every other path.
export const EVENTS_STREAM_PATH = '/events/stream';
export const eventsStreamUrl = () => BASE + EVENTS_STREAM_PATH;
