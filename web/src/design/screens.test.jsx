// The touch face renders from the shapes the live build passes: both rack
// faces and the list face's panel. Catches a prop renamed on one side only.
// (The web control center is src/v2, with its own tests.)
import { describe, it, expect, afterEach } from 'vitest';
import React from 'react';
import { render, screen, cleanup, fireEvent } from '@testing-library/react';
import { PlatesFace } from './rack/plates-face.jsx';
import { ListFace } from './rack/list-face.jsx';
import { buildShelves, buildRackLighting } from '../live/adapter.js';
import { RACK } from '../common/status.js';

afterEach(cleanup);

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
const ok = () => Promise.resolve(true);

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
