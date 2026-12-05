// The shelf-camera client talks only to the add-on's prefix, never to a
// controller route (the controller forwards the prefix to the add-on), and
// reads the add-on's entry from GET /addons.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import { BASE } from './api.js';
import { vision, visionImageUrl, visionLiveUrl, findAddon, VISION_PREFIX } from './vision.js';

const ROUTES = fs.readFileSync(path.resolve(__dirname, '../../../internal/api/testdata/routes.txt'), 'utf8')
  .split('\n').filter(Boolean).map((l) => l.split(' ')[1]);

describe('vision add-on client', () => {
  let calls;
  beforeEach(() => {
    calls = [];
    vi.stubGlobal('fetch', vi.fn(async (url, opts = {}) => {
      calls.push({ method: (opts.method || 'GET').toUpperCase(), url: String(url), body: opts.body ? JSON.parse(opts.body) : null });
      return { ok: true, status: 200, json: async () => ({}) };
    }));
  });
  afterEach(() => vi.unstubAllGlobals());

  it('every call stays under the add-on prefix', async () => {
    for (const name of Object.keys(vision)) {
      calls = [];
      await vision[name]('x1', 'x2');
      expect(calls.length, `${name} made no request`).toBe(1);
      const p = calls[0].url.slice(BASE.length).split('?')[0];
      expect(calls[0].url.startsWith(BASE + VISION_PREFIX), `${name} → ${calls[0].url}`).toBe(true);
      expect(p === VISION_PREFIX || p.startsWith(VISION_PREFIX + '/'), `${name} → ${p}`).toBe(true);
    }
    for (const u of [visionImageUrl(7), visionLiveUrl('shelf-2')]) expect(u.startsWith(BASE + VISION_PREFIX + '/')).toBe(true);
  });

  it('the prefix overlaps no controller route', () => {
    expect(ROUTES.filter((r) => r === '/api/v1' + VISION_PREFIX || r.startsWith('/api/v1' + VISION_PREFIX + '/'))).toEqual([]);
  });

  it('settings go to the add-on, not the controller settings', async () => {
    await vision.saveSettings({ interval_minutes: 120 });
    expect(calls[0]).toEqual({ method: 'PUT', url: BASE + '/vision/settings', body: { interval_minutes: 120 } });
  });

  it('finds the add-on in the /addons reply, or null when it is not installed', () => {
    expect(findAddon({ addons: [{ name: 'vision', title: 'Cameras', up: true }] })).toEqual({ name: 'vision', title: 'Cameras', up: true });
    expect(findAddon({ addons: [] })).toBeNull();
    expect(findAddon(null)).toBeNull();
  });
});
