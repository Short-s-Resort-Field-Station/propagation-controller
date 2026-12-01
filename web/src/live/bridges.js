// The stores the dashboard hands to its tabs; the design components never
// import live/.
//
// Two kinds of shape cross this boundary. Rack state (shelves, the rack's
// lights and fans, alerts, the event log, species profiles) is translated in
// adapter.js into the shapes the screens draw. The batch and control-box
// stores pass the API's own JSON through: those tabs read the fields
// specified in docs/BATCH-FORMAT.md. Every list method resolves to the array
// itself. Add-on tabs fetch for themselves (docs/ADDONS.md §5).
//
// Error contracts at this boundary:
//   - useUnitState actions (water, lights, assign, ...) resolve true or false
//     and never reject; a rejection has already been toasted.
//   - Stores and the Controls tab's loadRack/applyRack reject with the
//     backend's Error, and each component shows the message where the action
//     was taken.
// Store verbs follow the HTTP effect: list/get read, create adds, update
// changes (PUT or PATCH), remove deletes.
import { api, BASE, exportUrl } from './api.js';
import { buildLog } from './adapter.js';
import { buildProfileFields, profileSettings } from './storedSettings.js';
import { toSession } from '../common/roles.js';
import { PERIODS } from '../common/time.js';

/** @typedef {{key:string, name:string}} ShelfOption  a shelf a batch can be on */

/**
 * The shelves a batch can be on, from the hook's shelves.
 * @returns {ShelfOption[]}
 */
export const shelfOptions = (shelves) => shelves.map((s) => ({ key: s.zoneKey, name: 'Shelf ' + Number(s.n) }));

const listOf = (key) => (r) => (r && r[key]) || [];

// The control box itself (network, signal, build, uptime). Signed-in only.
export const loadBox = () => api.box();

/**
 * The Batches tab: the batch records, their log, the two CSV sheets and the
 * shelves a batch can sit on. Records are the API's batch JSON.
 *
 * @typedef {Object} BatchStore
 * @property {() => Promise<Object[]>} list
 * @property {(id:number) => Promise<Object>} get       a batch with its log
 * @property {(body:Object) => Promise<Object>} create
 * @property {(id:number, body:Object) => Promise<Object>} update
 * @property {(id:number, line:Object) => Promise<Object>} log  adds a log line, resolves the batch
 * @property {{batches:string, log:string}} exportUrls
 * @property {ShelfOption[]} shelves
 *
 * @param {ShelfOption[]} shelves
 * @returns {BatchStore}
 */
export function makeBatchStore(shelves) {
  return {
    list: () => api.batches().then(listOf('batches')),
    get: api.batch, create: api.createBatch, update: api.updateBatch, log: api.logBatch,
    exportUrls: { batches: exportUrl('batches'), log: exportUrl('log') },
    shelves,
  };
}

/**
 * The add-ons with a dashboard tab (docs/ADDONS.md §2, §5), and the API base
 * a tab is handed. Each listed add-on is the API's JSON: name, title, tab
 * (a path under /api/v1), up. A failed read is no add-on tabs: the
 * controller's own tabs never wait on it.
 */
export const addonHost = {
  base: BASE,
  list: () => api.addons().then(listOf('addons')).catch(() => []),
  // The module URL for a tab path from /addons ("/api/v1/vision/ui/tab.js").
  moduleUrl: (tab) => BASE.replace(/\/api\/v1$/, '') + tab,
};

/**
 * Species profiles for the assign and edit modal, in the modal's own field
 * names: each listed profile carries `fields` (adapter.buildProfileFields),
 * and create/update take them.
 */
export const profiles = {
  list: (speciesId) => api.speciesProfiles(speciesId).then(listOf('profiles'))
    .then((list) => list.map((p) => ({ id: p.id, name: p.name, stage: p.stage, speciesId: p.species_id, fields: buildProfileFields(p.settings) }))),
  create: ({ speciesId, stage, name, fields }) => api.createProfile({ species_id: speciesId, stage, name, settings: profileSettings(fields) }),
  update: (id, { name, stage, fields }) => api.updateProfile(id, { name, stage, settings: profileSettings(fields) }),
};

// Accounts for the sign-in, setup and operators modals. Sign-in and setup
// resolve to the dashboard session (common/roles.js).
export const accounts = {
  login: (username, password) => api.login(username, password).then((r) => toSession(r.user)),
  setup: (username, password) => api.setup(username, password).then((r) => toSession(r.user)),
  list: () => api.listUsers().then(listOf('users')),
  create: (username, password, role) => api.createUser(username, password, role),
  update: (username, body) => api.updateUser(username, body),
};

// The event history modal: the unit's own log over a PERIODS window.
export const loadHistory = async (period) =>
  buildLog(await api.eventsSince(new Date(Date.now() - PERIODS[period].hours * 3600e3).toISOString(), 500));
