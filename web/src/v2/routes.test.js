import { describe, it, expect } from 'vitest';
import { parseRoute } from './App.jsx';
import { gate } from './ui.jsx';
import { validate, toForm } from './ShelfPage.jsx';
import { cameraSettingsErrors, cameraAddonNotice } from './CamerasPage.jsx';

describe('parseRoute keeps the old links and adds #shelf-N', () => {
  it.each([
    ['', 'rack'], ['#dashboard', 'rack'], ['#shelves', 'shelf'], ['#shelf', 'shelf'], ['#environmental', 'history'],
    ['#controls', 'settings'], ['#batches', 'batches'], ['#cameras', 'cameras'], ['#alerts', 'alerts'], ['#nonsense', 'rack'],
  ])('%s -> %s', (h, page) => expect(parseRoute(h).page).toBe(page));
  it('reads a shelf number and a section', () => {
    expect(parseRoute('#shelf-2/water')).toEqual({ page: 'shelf', n: '02', section: 'water' });
    expect(parseRoute('#history-3')).toMatchObject({ page: 'history', n: '03' });
    expect(parseRoute('#settings/people')).toMatchObject({ page: 'settings', section: 'people' });
  });
});

describe('gate mirrors the API roles', () => {
  it('locks by role and says why', () => {
    expect(gate(null, true, 'Steward')).toEqual({ ok: false, why: 'Sign in as a Steward to change this.' });
    expect(gate('Grower', true, 'Grower').ok).toBe(true);
    expect(gate('Grower', true, 'Steward').why).toMatch(/Only a Steward/);
    expect(gate('Viewer', true, 'Grower').ok).toBe(false);
    expect(gate('Steward', false, 'Grower').why).toMatch(/out of reach/);
    expect(gate('Viewer', false, 'Signed').ok).toBe(true);
  });
});

describe('shelf form', () => {
  const s = { n: '01', assigned: true, hasRule: true, lo: 12, hi: 21, raw: { speciesList: [{ name: 'Bald Cypress', latin: 'Taxodium distichum' }],
    durMin: 5, drainMin: 5, minIntervalMin: 0, maxCycles: null, purgeAfterMin: 60, purgeSec: 60, ruleEnabled: false, offlineBehavior: 'ignore', ecLo: 0, ecHi: 600, tempLo: null, tempHi: null } };
  it('loads the rule fields, with no daily cap as 0', () => {
    expect(toForm(s)).toMatchObject({ coolMin: 0, maxCycles: 0, ruleEnabled: false, offlineBehavior: 'ignore', tempLo: 0, ecHi: 600 });
  });
  it('flags a reversed band but allows a skipped side', () => {
    expect(validate({ ...toForm(s), lo: 30, hi: 20 }).band).toBeTruthy();
    expect(validate({ ...toForm(s), ecLo: 0, ecHi: 600 }).ec).toBeUndefined();
    expect(validate({ ...toForm(s), ecLo: 700, ecHi: 600 }).ec).toBeTruthy();
    expect(validate({ ...toForm(s), speciesList: [] }).speciesList).toBeTruthy();
  });
});

describe('camera settings follow the server rule', () => {
  const base = { interval_minutes: 150, keep_days: 14, plants_lost_alert: 2, green_drop_pct: 30, silent_minutes: 360 };
  it('silent minutes are 0 or at least twice the interval', () => {
    expect(cameraSettingsErrors(base)).toEqual({});
    expect(cameraSettingsErrors({ ...base, silent_minutes: 0 })).toEqual({});
    expect(cameraSettingsErrors({ ...base, silent_minutes: 200 }).silent_minutes).toMatch(/300/);
    expect(cameraSettingsErrors({ ...base, interval_minutes: 2 }).interval_minutes).toBeTruthy();
  });
});

describe('the camera add-on', () => {
  it('is called only once /addons says it is installed and answering', () => {
    expect(cameraAddonNotice({ checked: true, installed: true, up: true })).toBeNull();
    expect(cameraAddonNotice(undefined).kind).toBe('wait');
    expect(cameraAddonNotice({ checked: false }).kind).toBe('wait');
    expect(cameraAddonNotice({ checked: true, installed: false, up: false }).title).toBe('Shelf cameras add-on isn’t installed');
    expect(cameraAddonNotice({ checked: true, installed: true, up: false }).kind).toBe('down');
  });
});
