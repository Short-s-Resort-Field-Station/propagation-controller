// The shelf-camera add-on (docs/ADDONS.md). The cameras are not the
// controller's: a separate service serves them, and the controller forwards
// every request under the add-on's prefix to it with the caller's identity.
// Nothing here is in the controller's route table, so these calls live apart
// from api.js; vision.test.js checks they all stay under the prefix.
//
// Before calling any of them, a screen asks the controller whether the
// add-on is installed and answering (GET /addons, findAddon below). Without
// it the prefix is just an unknown path on the controller.
import { BASE, req, post, put, del } from './api.js';

// The add-on's configured name and URL prefix under /api/v1.
export const VISION_ADDON = 'vision';
export const VISION_PREFIX = '/vision';

const seg = encodeURIComponent;
const V = (p) => VISION_PREFIX + p;

export const vision = {
  status: () => req(V('')),
  settings: () => req(V('/settings')),
  // Fields left out keep their stored value; a bad value is refused (400).
  saveSettings: (body) => put(V('/settings'), body),
  captures: (cameraKey, limit = 200) => req(V(`/captures?camera=${seg(cameraKey)}&limit=${limit}`)),
  capture: (id) => req(V(`/captures/${seg(id)}`)),
  captureNow: () => post(V('/capture-now')),
  ackAlert: (id) => post(V(`/alerts/${seg(id)}/ack`)),
  saveCamera: (key, body) => put(V(`/cameras/${seg(key)}`), body),
  removeCamera: (key) => del(V(`/cameras/${seg(key)}`)),
  livePlants: (key) => req(V(`/live/${seg(key)}/plants`)),
  assess: (id) => post(V(`/captures/${seg(id)}/assess`)),
  water: (key, hours = 48) => req(V(`/water?camera=${seg(key)}&hours=${hours}`)),
  putPlants: (id, plants) => put(V(`/captures/${seg(id)}/plants`), { plants }),
  removePlants: (id) => del(V(`/captures/${seg(id)}/plants`)),
  devices: () => req(V('/devices')),
  createDevice: (name) => post(V('/devices'), { name }),
  removeDevice: (id) => del(V(`/devices/${seg(id)}`)),
};

// Pictures load by <img>, not fetch.
export const visionImageUrl = (id) => BASE + V(`/captures/${seg(id)}/image`);
// The newest small frame the camera box sent; the cache-buster makes each
// poll a fresh fetch.
export const visionLiveUrl = (key) => BASE + V(`/live/${seg(key)}`) + '?t=' + Date.now();

// The add-on's entry from GET /addons ({name, title, tab, up}), or null when
// it is not installed.
export function findAddon(addonsResp, name = VISION_ADDON) {
  return ((addonsResp && addonsResp.addons) || []).find((a) => a && a.name === name) || null;
}
