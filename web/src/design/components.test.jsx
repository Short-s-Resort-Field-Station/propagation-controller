// Behaviour of the stateful screens: the shelf detail offers only what the
// shelf can do, offline controls are inert, the assign modal sends exactly
// the fields useUnitState.assign reads, and Escape closes the top modal only.
import { describe, it, expect, vi, afterEach } from 'vitest';
import React from 'react';
import { render, screen, fireEvent, cleanup } from '@testing-library/react';
import { PlateDetail } from './rack/plates-face.jsx';
import { AssignModal } from './flows.jsx';
import { Confirm } from './modal.jsx';
import { SHELF } from '../common/status.js';

afterEach(cleanup);

const shelf = (over = {}) => ({
  n: '02', zoneKey: 'zone_2', active: true, assigned: true, species: 'Possumhaw Holly', latin: 'Ilex decidua',
  moisture: 50, lo: 40, hi: 60, hasRule: true, probe: true, temp: 72, ec: 900, ecBand: null, tempBand: null,
  status: SHELF.HEALTHY, cycle: null, queued: null, purgeDue: null, raw: { purgeSec: 60, drainMin: 5 },
  ...over,
});

const rack = { lightOn: false, lightOverride: null, lightSchedule: { on: '06:00', off: '19:00' }, fanOn: false, fanOverride: null, pumpOn: false };
const noop = () => {};
// Every callback PlateDetail takes, as no-ops, plus the rack.
const detail = (over) => ({ rack, onBack: noop, onWater: noop, onDrain: noop, onPurge: noop, onStop: noop, onCancel: noop,
  onLight: noop, onFan: noop, onSetEnabled: noop, onSetMaintenance: noop, ...over });

const buttons = () => screen.getAllByRole('button').map((b) => b.textContent);

describe('PlateDetail', () => {
  it('offers only Stop while the shelf drains', () => {
    render(<PlateDetail s={shelf({ status: SHELF.DRAINING, cycle: { state: 'draining', duration: 300 } })} busy {...detail()}/>);
    expect(buttons()).toContain('Stop');
    expect(buttons().some((t) => t.includes('Water Now'))).toBe(false);
    expect(buttons()).not.toContain('Drain');
    expect(screen.getByText('Draining · valve open · pump off · 300 s')).toBeTruthy();
  });

  it('offers Cancel for a queued shelf', () => {
    const onCancel = vi.fn();
    render(<PlateDetail s={shelf({ queued: { pos: 2, kind: 'Water', behind: '01' } })} {...detail({ onCancel })}/>);
    fireEvent.click(screen.getByText('Cancel'));
    expect(onCancel).toHaveBeenCalled();
    expect(screen.getByText('Water queued · after Shelf 01')).toBeTruthy();
  });

  it('is inert while the controller is offline', () => {
    const onLight = vi.fn();
    render(<PlateDetail s={shelf()} connection="offline" lastSync="14:21" {...detail({ onLight })}/>);
    expect(screen.getByText('Controller offline — last reading 14:21')).toBeTruthy();
    for (const label of ['On', 'Off', 'Auto']) {
      for (const b of screen.getAllByText(label)) expect(b.disabled).toBe(true);
    }
    fireEvent.click(screen.getAllByText('On')[0]);
    expect(onLight).not.toHaveBeenCalled();
  });

  it('sends the light mode as a word', () => {
    const onLight = vi.fn();
    render(<PlateDetail s={shelf()} {...detail({ onLight })}/>);
    fireEvent.click(screen.getAllByText('On')[0]);
    fireEvent.click(screen.getAllByText('Auto')[0]);
    expect(onLight.mock.calls).toEqual([['on'], ['auto']]);
  });
});

const profiles = { list: () => Promise.resolve([]), create: noop, update: noop };
const catalog = [
  { id: 'ILDE', species: 'Possumhaw Holly', tag: 'ILEX DECIDUA', hab: 'Shrub', lo: 40, hi: 70, ecLo: 500, ecHi: 1500, tempLo: 68, tempHi: 78 },
];

describe('AssignModal', () => {
  it('sends the fields useUnitState.assign reads', () => {
    const onAssign = vi.fn();
    render(<AssignModal shelfN="02" catalog={catalog} profiles={profiles} onAssign={onAssign} onClose={() => {}}/>);
    fireEvent.click(screen.getByText('Assign & Activate'));
    expect(onAssign).toHaveBeenCalledTimes(1);
    const fields = onAssign.mock.calls[0][0];
    expect(Object.keys(fields).sort()).toEqual([
      'drainMin', 'durMin', 'ecHi', 'ecLo', 'hi', 'lo', 'maxCycles', 'minIntervalMin',
      'profileId', 'profileName', 'purgeAfterMin', 'purgeSec', 'speciesId', 'speciesList', 'stage', 'tempHi', 'tempLo',
    ]);
    expect(fields).toMatchObject({ lo: 40, hi: 70, speciesId: 'ILDE', speciesList: [{ name: 'Possumhaw Holly', latin: 'ILEX DECIDUA' }] });
  });

  it('says so when the species register has not arrived', () => {
    render(<AssignModal shelfN="02" catalog={[]} profiles={profiles} onAssign={() => {}} onClose={() => {}}/>);
    expect(screen.getByText(/Species list unavailable/)).toBeTruthy();
    expect(screen.queryByText('Assign & Activate')).toBeNull();
  });
});

describe('Escape', () => {
  it('closes only the topmost modal', () => {
    const under = vi.fn(), top = vi.fn();
    render(<div>
      <Confirm title="Under" body="" onCancel={under} onConfirm={() => {}}/>
      <Confirm title="Top" body="" onCancel={top} onConfirm={() => {}}/>
    </div>);
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(top).toHaveBeenCalledTimes(1);
    expect(under).not.toHaveBeenCalled();
  });
});
