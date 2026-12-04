// Thin REST client for the propagationd API (spec §15).

// The app is served under /propagate/ (public reverse proxy and the Go server's
// mirror mount), so every API call carries the prefix too.
export const BASE = '/propagate/api/v1';

// Audit 3.5: a wedged daemon or black-holed Wi-Fi path must not leave fetches
// pending forever — GETs give up after 4 s, mutations after 8 s.
// 2026-11-15: through the Cloudflare tunnel a round trip can run 1.5 s on a
// slow evening, and the Environmental charts pull nine series — a 4 s
// patience made the page call the controller unreachable while it was
// merely far away. Polls get 8 s, chart series 20 s.
const GET_TIMEOUT_MS = 8000;
const MUTATION_TIMEOUT_MS = 8000;
const SERIES_TIMEOUT_MS = 20000;

// Audit 3.10/3.11: the dashboard registers a handler here so any 401 (expired
// cookie, revoked account) clears its session and reopens sign-in. Login
// itself is exempt — a wrong password is a 401 too and the modal shows it.
let unauthorizedHandler = null;
export function onUnauthorized(fn) { unauthorizedHandler = fn; }

function withTimeout(opts) {
  const o = opts ? { ...opts } : {};
  if (!o.signal && typeof AbortSignal !== 'undefined' && AbortSignal.timeout) {
    const isGet = !o.method || o.method === 'GET';
    o.signal = AbortSignal.timeout(isGet ? GET_TIMEOUT_MS : MUTATION_TIMEOUT_MS);
  }
  return o;
}

async function req(path, opts) {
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
  return res.json();
}

// A DELETE that answers 204 has no body to parse.
async function reqEmpty(path, opts) {
  let res;
  try {
    res = await fetch(BASE + path, withTimeout(opts));
  } catch (e) {
    throw new Error(e && e.name === 'TimeoutError' ? 'no reply from the controller — check the status before retrying' : (e && e.message) || 'network error');
  }
  if (!res.ok) {
    let msg = res.statusText;
    try { msg = (await res.json()).error || msg; } catch { /* keep statusText */ }
    if (res.status === 401 && unauthorizedHandler) {
      try { unauthorizedHandler(msg); } catch { /* never mask the real error */ }
    }
    const err = new Error(msg);
    err.status = res.status;
    throw err;
  }
  return true;
}

const post = (path, body) => req(path, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body || {}),
});

export const api = {
  session: () => req('/auth/session'),
  login: (username, password) => post('/auth/login', { username, password }),
  logout: () => post('/auth/logout'),
  setup: (username, password) => post('/auth/setup', { username, password }),
  listUsers: () => req('/users'),
  createUser: (username, password, role) => post('/users', { username, password, role }),
  updateUser: (username, body) => req(`/users/${encodeURIComponent(username)}`, {
    method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  }),
  deleteUser: (username) => req(`/users/${encodeURIComponent(username)}`, { method: 'DELETE' }),

  health: () => req('/health'),
  // Propagation batches and their dated log (2026-11-17).
  batches: () => req('/batches'),
  batch: (id) => req(`/batches/${id}`),
  createBatch: (body) => post('/batches', body),
  patchBatch: (id, body) => req(`/batches/${id}`, {
    method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}),
  }),
  logBatch: (id, body) => post(`/batches/${id}/log`, body),
  // Removing a batch for good is a Steward's call; the daemon answers 204.
  deleteBatch: (id) => reqEmpty(`/batches/${id}`, { method: 'DELETE' }),
  // Shelf cameras (2026-11-21): pictures and pot counts posted by a camera box.
  vision: () => req('/vision'),
  visionCaptures: (cameraKey, limit = 200) => req(`/vision/captures?camera=${encodeURIComponent(cameraKey)}&limit=${limit}`),
  visionCapture: (id) => req(`/vision/captures/${id}`),
  visionCaptureNow: () => post('/vision/capture-now'),
  visionAckAlert: (id) => post(`/vision/alerts/${id}/ack`),
  visionSaveCamera: (key, body) => req(`/vision/cameras/${encodeURIComponent(key)}`, {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}),
  }),
  visionDeleteCamera: (key) => reqEmpty(`/vision/cameras/${encodeURIComponent(key)}`, { method: 'DELETE' }),
  visionLivePlants: (key) => req(`/vision/live/${encodeURIComponent(key)}/plants`),
  visionAssess: (id) => post(`/vision/captures/${id}/assess`),
  visionWater: (key, hours = 48) => req(`/vision/water?camera=${encodeURIComponent(key)}&hours=${hours}`),
  visionPutPlants: (id, plants) => req(`/vision/captures/${id}/plants`, {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ plants }),
  }),
  visionDeletePlants: (id) => req(`/vision/captures/${id}/plants`, { method: 'DELETE' }),
  visionDevices: () => req('/vision/devices'),
  visionCreateDevice: (name) => post('/vision/devices', { name }),
  visionDeleteDevice: (id) => reqEmpty(`/vision/devices/${id}`, { method: 'DELETE' }),
  // The control box itself: network, signal, build, uptime. Signed-in only.
  box: () => req('/system/box'),
  zones: () => req('/irrigation/zones'),
  sensors: () => req('/sensors'),
  lighting: () => req('/lighting/status'),
  relays: () => req('/relays'),
  events: (limit = 8) => req(`/events?limit=${limit}`),
  // Event history (2026-11-17): the unit's real log from a start time; the
  // daemon caps a page at 500 rows, newest first.
  eventsSince: (fromISO, limit = 500) => req(`/events?limit=${limit}&from=${encodeURIComponent(fromISO)}`),
  safety: () => req('/safety/status'),
  species: () => req('/species'),
  // change 3: species profiles (per-species, per-stage saved settings).
  speciesProfiles: (speciesId) => req('/species-profiles' + (speciesId ? `?species=${encodeURIComponent(speciesId)}` : '')),
  createProfile: (body) => post('/species-profiles', body),
  updateProfile: (id, body) => req(`/species-profiles/${id}`, {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  }),
  deleteProfile: (id) => req(`/species-profiles/${id}`, { method: 'DELETE' }),
  cycles: (limit = 50) => req(`/irrigation/cycles?limit=${limit}`),
  moistureControl: (zoneKey) => req(`/irrigation/zones/${zoneKey}/moisture-control`),
  // Web Push (2026-11-15): this browser's subscription and its switches.
  pushVapid: () => req('/push/vapid'),
  pushLookup: (endpoint) => post('/push/subscriptions/lookup', { endpoint }),
  pushUpsert: (body) => req('/push/subscriptions', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  pushDelete: (endpoint) => req('/push/subscriptions', { method: 'DELETE', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ endpoint }) }),
  pushTest: (endpoint) => post('/push/subscriptions/test', { endpoint }),
  readings: (sensorKey, limit = 500) => req(`/sensors/${sensorKey}/readings?limit=${limit}`),
  // Timeline series (2026-11-11): interval "hour" = stored hourly aggregates
  // (limit covers a season), or a bucket width like "5m" for the 24-hour view.
  series: (sensorKey, fromISO, interval = 'hour') =>
    req(`/sensors/${sensorKey}/readings?interval=${encodeURIComponent(interval)}&from=${encodeURIComponent(fromISO)}&limit=2400`,
      typeof AbortSignal !== 'undefined' && AbortSignal.timeout ? { signal: AbortSignal.timeout(SERIES_TIMEOUT_MS) } : undefined),
  lightingSchedule: () => req('/lighting/schedule'),
  settings: () => req('/settings'),
  putSettings: (body) => req('/settings', {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  }),
  // change 2 (maintenance): system-wide suspend of irrigation automation.
  setMaintenance: (active) => req('/settings', {
    method: 'PUT', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ maintenance: { active } }),
  }),

  runZone: (zoneKey, actor) => post(`/irrigation/zones/${zoneKey}/run`, { actor, reason: 'water now' }),
  drainZone: (zoneKey, actor) => post(`/irrigation/zones/${zoneKey}/drain`, { actor, reason: 'drain tray' }),
  // Hand purge (2026-11-13): same valve-open/pump-off as Drain, but for the
  // shelf's purge_seconds; the backend tags it "purge" in history.
  purgeZone: (zoneKey, actor) => post(`/irrigation/zones/${zoneKey}/drain`, { actor, purge: true, reason: 'purge tray' }),
  stopZone: (zoneKey, actor) => post(`/irrigation/zones/${zoneKey}/stop`, { actor }),
  patchZone: (zoneKey, body) => req(`/irrigation/zones/${zoneKey}`, {
    method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  }),
  putMoistureControl: (zoneKey, body) => req(`/irrigation/zones/${zoneKey}/moisture-control`, {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  }),
  // mode: on | off | auto. expiresMinutes > 0 makes an on/off override lapse
  // back to the schedule on its own (audit 3.10); 0/undefined = until cleared.
  lightingSet: (mode, actor, expiresMinutes) => post(`/lighting/${mode}`,
    expiresMinutes > 0 ? { actor, expires_minutes: expiresMinutes } : { actor }),
  putLightingSchedule: (sch) => req('/lighting/schedule', {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(sch),
  }),
  // Circulation fans: the lighting scheduler bound to the fan relay
  // (2026-11-10). Same shapes as /lighting/*.
  fans: () => req('/fans/status'),
  fansSchedule: () => req('/fans/schedule'),
  putFansSchedule: (sch) => req('/fans/schedule', {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(sch),
  }),
  fansSet: (mode, actor, expiresMinutes) => post(`/fans/${mode}`,
    expiresMinutes > 0 ? { actor, expires_minutes: expiresMinutes } : { actor }),
  setRelay: (channel, state, actor, reason) => post(`/relays/${channel}/set`, { state, actor, reason }),
  emergencyStop: (actor) => post('/safety/emergency-stop', { actor }),
  // Hidden touch-screen power-down: stops cycles, relays off, then the OS halts.
  shutdown: (actor) => post('/system/shutdown', { actor, reason: 'shutdown from the screen' }),
  safetyReset: (actor) => post('/safety/reset', { actor }),
  // Clear one latched lockout (Steward). Lockouts that track a live
  // condition, like a low reservoir, refuse with 409 and clear themselves.
  clearLockout: (key, actor) => post(`/safety/lockouts/${encodeURIComponent(key)}/clear`, { actor }),
};

// Downloads the browser fetches by itself (a link, not a call): the two sheets
// of the batch format. Checked against the route table by the contract test.
export const EXPORT_PATHS = { batches: '/export/batches.csv', log: '/export/batch-log.csv' };
export const exportUrl = (which) => BASE + EXPORT_PATHS[which];
// A shelf picture, loaded by an <img> tag. Checked by the contract test too.
export const VISION_IMAGE_PATH = (id) => `/vision/captures/${id}/image`;
export const visionImageUrl = (id) => BASE + VISION_IMAGE_PATH(id);
// A shelf's live view: the newest small frame the camera box sent, polled by
// an <img>. The cache-buster makes each poll a fresh fetch.
export const VISION_LIVE_PATH = (key) => `/vision/live/${encodeURIComponent(key)}`;
export const visionLiveUrl = (key) => BASE + VISION_LIVE_PATH(key) + '?t=' + Date.now();
