// Every screen renders from the shapes the live build passes: each dashboard
// tab, both rack faces and the list face's panel. Catches a prop renamed on
// one side only.
import { describe, it, expect, afterEach } from 'vitest';
import React from 'react';
import { render, screen, cleanup, fireEvent, act } from '@testing-library/react';
import { Dashboard } from './dashboard.jsx';
import { PlatesFace } from './rack/plates-face.jsx';
import { ListFace } from './rack/list-face.jsx';
import { buildShelves, buildRackLighting } from '../live/adapter.js';
import { toSession } from '../common/roles.js';
import { RACK } from '../common/status.js';

afterEach(() => { cleanup(); window.location.hash = ''; });

const fresh = new Date(Date.now() - 30e3).toISOString();
const shelves = buildShelves({
  zonesResp: { zones: [
    { zone_key: 'zone_1', enabled: true, soil_sensor_key: 'soil_zone_1_moisture', latest: { moisture: 52, read_at: fresh },
      config: { species_list: [{ name: 'Bald Cypress', latin: 'Taxodium distichum' }], purge_seconds: 60 } },
    { zone_key: 'zone_2', enabled: false, config: { species_list: [{ name: 'Switchgrass', latin: 'Panicum virgatum' }] } },
    { zone_key: 'zone_3', enabled: false, config: {} },
  ], engine: {} },
  sensorsResp: { sensors: [] },
  rules: { zone_1: { trigger_below: 40, recovered_above: 60, run_duration_seconds: 300 } },
  maintenance: false,
});
const rack = buildRackLighting({ lighting: { relay_state: 'on', schedule: { on_time: '06:00', off_time: '19:00' } }, fans: null, relays: { relays: [] } });
const unit = {
  shelves, species: [], reservoir: 60, reservoirOnline: true, reservoirCutoff: 20, rackStatus: RACK.OPERATIONAL,
  lockouts: [], latched: [], estop: false, rack, log: [], connection: 'online', lastSync: '10:00', maintenance: false,
  automation: { enabled: true, window: null }, toast: null,
};
const ok = () => Promise.resolve(true);
const actions = {
  water: ok, drain: ok, purge: ok, stop: ok, lights: ok, fans: ok, setAutomation: ok, emergencyStop: ok, shutdown: ok,
  safetyReset: ok, setMaintenance: ok, setShelfEnabled: ok, unassign: ok, assign: ok, dismissToast: () => {}, refresh: ok,
  loadRack: () => Promise.resolve({ lights: null, fans: null, window: null, reservoirCutoff: 20 }), applyRack: ok,
};
const list = () => Promise.resolve([]);
const stores = {
  batches: { list, get: list, create: list, update: list, log: list, exportUrls: { batches: '#', log: '#' }, shelves: [] },
  profiles: { list, create: ok, update: ok },
  loadBox: () => Promise.resolve({ hostname: 'piconium', build: 'abc' }),
};
const getSeries = () => Promise.resolve({ range: { fromMs: 0, toMs: 1 }, perShelf: [], water: new Array(14).fill(0), adherence: [], errors: 0 });

function renderDashboard(hash, session = toSession({ username: 'steward', role: 'admin' })) {
  window.location.hash = hash;
  return render(<Dashboard unit={unit} actions={actions} alerts={[]} onAck={() => {}} onAckAll={() => {}}
    session={session} onSignIn={() => {}} onSignOut={() => {}} push={{ supported: false, signedIn: true, categories: [] }}
    getSeries={getSeries} loadHistory={() => Promise.resolve([])} stores={stores}/>);
}

describe('Dashboard', () => {
  for (const [hash, heading] of [['dashboard', 'Operations Overview'], ['shelves', 'Shelf Management'], ['batches', 'Batches'],
    ['environmental', 'Environmental Monitoring'], ['controls', 'Rack Controls']]) {
    it(`renders the ${hash} tab`, async () => {
      await act(async () => { renderDashboard('#' + hash); });
      expect(screen.getAllByText(heading).length).toBeGreaterThan(0);
    });
  }

  it('tells a signed-in Grower that a shelf needs a Steward', async () => {
    await act(async () => { renderDashboard('#shelves', toSession({ username: 'g', role: 'operator' })); });
    expect(screen.getAllByText('Steward only').length).toBe(3);
    expect(screen.queryByText(/Sign in to/)).toBeNull();
  });

  it('asks the public to sign in', async () => {
    await act(async () => { renderDashboard('#shelves', null); });
    expect(screen.getByText('Sign in to edit')).toBeTruthy();
    expect(screen.getByText('Sign in to enable')).toBeTruthy();
    expect(screen.getByText('Sign in to assign')).toBeTruthy();
  });
});

describe('rack faces', () => {
  const face = { shelves, reservoir: 60, reservoirOnline: true, rackStatus: RACK.OPERATIONAL, lockouts: [], rack, clock: '10:00',
    day: '11 / 30 / 26', onWater: ok, onDrain: ok, onPurge: ok, onStop: ok, onShutdown: ok, onLight: ok, onFan: ok,
    theme: 'dark', connection: 'online', maintenance: false, onSetMaintenance: ok, onSetEnabled: ok, onDismissToast: () => {}, lastSync: '10:00' };

  it('the plates face opens a shelf', () => {
    render(<PlatesFace {...face} estop={false} latched={[]} onSafetyReset={ok} reservoirCutoff={20}/>);
    fireEvent.click(screen.getByText('Shelf · 01'));
    expect(screen.getByText('‹ Return')).toBeTruthy();
    expect(screen.getByText('06:00 – 19:00 · on now')).toBeTruthy();
  });

  it('the list face opens a shelf', () => {
    render(<ListFace {...face}/>);
    expect(screen.getByText('Pump · off')).toBeTruthy();
    fireEvent.click(screen.getByText('Bald Cypress'));
    expect(screen.getByText('‹ Close')).toBeTruthy();
  });
});

// Add-on tabs (docs/ADDONS.md §5), with a fake module standing in for the
// add-on's tab.js.
describe('add-on tabs', () => {
  const vision = { name: 'vision', title: 'Cameras', tab: '/api/v1/vision/ui/tab.js', up: true };
  function fakeModule() {
    const calls = [];
    const mod = {
      mount: (el, ctx) => {
        calls.push(['mount', ctx]);
        el.textContent = 'hello from ' + ctx.base;
        return { update: (c) => calls.push(['update', c]), unmount: () => calls.push(['unmount']) };
      },
    };
    return { calls, mod };
  }
  function renderWith(hash, addons, importer, extra = {}) {
    window.location.hash = hash;
    const host = { base: '/propagate/api/v1', moduleUrl: (tab) => '/propagate' + tab, importer };
    const props = { unit, actions: { ...actions, toast: extra.toast || (() => {}) }, alerts: [], onAck: () => {}, onAckAll: () => {},
      onSignIn: () => {}, onSignOut: () => {}, push: { supported: false, signedIn: true, categories: [] },
      getSeries, loadHistory: () => Promise.resolve([]), stores, addons, addonHost: host };
    const session = extra.session === undefined ? toSession({ username: 'steward', role: 'admin' }) : extra.session;
    const r = render(<Dashboard {...props} session={session}/>);
    return { ...r, rerenderWith: (more) => r.rerender(<Dashboard {...props} session={session} {...more}/>) };
  }
  const tabLabels = () => Array.from(document.querySelectorAll('.db-tab')).map((b) => b.textContent);

  it('puts the add-on tab where the Cameras tab sat', async () => {
    await act(async () => { renderWith('', [vision, { name: 'notab', title: 'No Tab', tab: '', up: true }], () => new Promise(() => {})); });
    expect(tabLabels()).toEqual(['Dashboard', 'Shelf Management', 'Batches', 'Cameras', 'Environmental', 'Controls']);
  });

  it('shows no add-on tabs without an add-on', async () => {
    await act(async () => { renderWith('', [], () => new Promise(() => {})); });
    expect(tabLabels()).toEqual(['Dashboard', 'Shelf Management', 'Batches', 'Environmental', 'Controls']);
  });

  for (const hash of ['#vision', '#cameras']) {
    it(`opens the tab from ${hash}, mounts it with ctx, and unmounts it on close`, async () => {
      const { calls, mod } = fakeModule();
      const urls = [];
      await act(async () => { renderWith(hash, [vision], (url) => { urls.push(url); return Promise.resolve(mod); }); });
      expect(urls).toEqual(['/propagate/api/v1/vision/ui/tab.js']);
      expect(screen.getByText('hello from /propagate/api/v1')).toBeTruthy();
      const ctx = calls[0][1];
      expect(calls[0][0]).toBe('mount');
      expect(ctx.base).toBe('/propagate/api/v1');
      expect(ctx.session).toEqual({ username: 'steward', role: 'admin' });
      expect(ctx.theme).toBe('dark');
      expect(typeof ctx.navigate).toBe('function');
      expect(typeof ctx.toast).toBe('function');
      await act(async () => { fireEvent.click(screen.getByText('Batches')); });
      expect(calls.at(-1)).toEqual(['unmount']);
    });
  }

  it('calls update when the session changes', async () => {
    const { calls, mod } = fakeModule();
    let r;
    await act(async () => { r = renderWith('#vision', [vision], () => Promise.resolve(mod)); });
    await act(async () => { r.rerenderWith({ session: null }); });
    const last = calls.at(-1);
    expect(last[0]).toBe('update');
    expect(last[1].session).toBeNull();
  });

  it('navigate switches dashboard tabs and toast reaches the dashboard toast', async () => {
    const { calls, mod } = fakeModule();
    const toasts = [];
    await act(async () => { renderWith('#vision', [vision], () => Promise.resolve(mod), { toast: (m, k) => toasts.push([m, k]) }); });
    const ctx = calls[0][1];
    ctx.toast('sign in again', 'error');
    expect(toasts).toEqual([['sign in again', 'error']]);
    await act(async () => { ctx.navigate('#shelves'); });
    expect(screen.getAllByText('Shelf Management').length).toBeGreaterThan(1);
    expect(calls.at(-1)).toEqual(['unmount']);
  });

  it('says the add-on is not running instead of loading it', async () => {
    const importer = () => { throw new Error('should not load'); };
    await act(async () => { renderWith('#vision', [{ ...vision, up: false }], importer); });
    expect(screen.getByText('Cameras is not running.')).toBeTruthy();
  });

  it('says the tab could not be loaded', async () => {
    await act(async () => { renderWith('#vision', [vision], () => Promise.reject(new Error('404'))); });
    expect(screen.getByText('Cameras could not be loaded.')).toBeTruthy();
    cleanup();
    await act(async () => { renderWith('#vision', [vision], () => Promise.resolve({ notMount: true })); });
    expect(screen.getByText('Cameras could not be loaded.')).toBeTruthy();
  });

  it('falls back to the Dashboard for a hash that names no tab', async () => {
    await act(async () => { renderWith('#nothing', [vision], () => new Promise(() => {})); });
    expect(screen.getAllByText('Operations Overview').length).toBeGreaterThan(0);
  });
});
