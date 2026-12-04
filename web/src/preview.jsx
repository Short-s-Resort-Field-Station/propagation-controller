// Design harness: renders the screens with demo data and NO live event stream
// or network calls, so headless Chrome can screenshot them. Not shipped.
//
// Control center (v2), with the page in the hash like the real app:
//   /preview.html?role=Steward&theme=dark#rack
//   /preview.html?role=Grower&theme=light#shelf-1
//   ?role=  Steward | Grower | Viewer | (empty: signed out)
//   ?scene= normal | trouble   (e-stop, latched lockout, maintenance, queued, ...)
//   ?online=0                   (the controller out of reach)
// Touch face (dark instrument, 880×528): #touch, #touch-detail, #touch-maint,
//   #touch-home-maint, #touch-busy, #touch-offline, #touch-locked.
import React from 'react';
import ReactDOM from 'react-dom/client';
import { RackDisplay2 } from './design/rack2.jsx';
import { App } from './v2/App.jsx';
import { useDemoUnit } from './v2/demo.js';

const hash = (typeof location !== 'undefined' ? location.hash : '').replace('#', '');
const q = new URLSearchParams(typeof location !== 'undefined' ? location.search : '');

const touchShelves = [
  { n: '01', active: true, assigned: true, moisture: 68, temp: 74, ec: 1150, lo: 60, hi: 78, ecBand: [500, 1500], tempBand: [68, 78],
    light: true, on: '06:00', off: '19:00', lastWater: '14:32', lastWaterDate: '07/09/26', usage: '2.4 min',
    species: 'Bald Cypress + Possumhaw Holly', tag: 'TAXODIUM DISTICHUM', status: 'Healthy', stripe: 'var(--river)', fan: 4, raw: {}, hasRule: false },
  { n: '02', active: true, assigned: true, moisture: 52, temp: 76, ec: 1320, lo: 58, hi: 74, ecBand: [600, 1600], tempBand: [70, 80],
    light: true, on: '06:00', off: '19:30', lastWater: '09:05', lastWaterDate: '07/09/26', usage: '3.1 min',
    species: 'Possumhaw Holly', tag: 'ILEX DECIDUA', status: 'Dry', stripe: 'var(--ochre)', fan: 6, raw: {} },
  { n: '03', active: false, assigned: true, moisture: 0, temp: 0, ec: null, lo: 62, hi: 80,
    light: false, on: '—', off: '—', lastWater: '11:48', usage: '—',
    species: 'Switchgrass', tag: 'PANICUM VIRGATUM', status: 'Disabled', stripe: 'var(--sage)', fan: 0, raw: {} },
];

function Touch() {
  const busy = touchShelves.map((s) => (s.n === '01' ? { ...s, status: 'Draining', cycle: { state: 'draining', duration: 300 } } : s));
  const variants = {
    touch: { shelves: touchShelves, rackStatus: 'Operational' },
    'touch-detail': { shelves: touchShelves, rackStatus: 'Operational', maintenance: true, initialOpen: '01' },
    'touch-maint': { shelves: touchShelves, rackStatus: 'Maintenance', maintenance: true, initialOpen: '01' },
    'touch-home-maint': { shelves: touchShelves, rackStatus: 'Maintenance', maintenance: true, toast: { text: 'Water: pump is locked out: pump_max_runtime', at: 0 } },
    'touch-busy': { shelves: busy, rackStatus: 'Draining', initialOpen: '01' },
    'touch-offline': { shelves: touchShelves, rackStatus: 'Operational', connection: 'offline', initialOpen: '01', lastSync: '14:21' },
    'touch-locked': { shelves: touchShelves, rackStatus: 'Locked Out', lockouts: ['pump_max_runtime'], reservoirOnline: false },
  };
  const v = variants[hash] || variants.touch;
  return (
    <div style={{ width: 880, height: 528, background: '#14110C' }}>
      <RackDisplay2 shelves={v.shelves} reservoir={78} reservoirOnline={v.reservoirOnline !== false} rackStatus={v.rackStatus}
        lockouts={v.lockouts || []} toast={v.toast || null} lastSync={v.lastSync || '14:32'}
        layout="gauges" clock="14:32" day="07 / 09 / 26" theme="dark"
        maintenance={!!v.maintenance} initialOpen={v.initialOpen || null}
        onWater={() => Promise.resolve(true)} onDrain={() => Promise.resolve(true)} onPurge={() => Promise.resolve(true)} onStop={() => Promise.resolve(true)}
        onLight={() => {}} onFan={() => {}} onThemeToggle={() => {}}
        onSetMaintenance={() => {}} onSetEnabled={() => {}} onUnlock={() => {}} connection={v.connection || 'online'} locked={false} />
    </div>
  );
}

function V2() {
  const role = q.has('role') ? q.get('role') : 'Steward';
  const unit = useDemoUnit({ role: role || null, scene: q.get('scene') || 'normal', online: q.get('online') !== '0' });
  return <App unit={unit} />;
}

async function boot() {
  if (hash.startsWith('touch')) {
    await import('./design/pgui.css');
    await import('./live/overrides.css');
    document.body.style.margin = '0';
    document.body.style.background = '#14110C';
    ReactDOM.createRoot(document.getElementById('root')).render(<Touch />);
    return;
  }
  await import('./v2/fonts.css');
  await import('./v2/v2.css');
  const theme = q.get('theme');
  if (theme === 'light' || theme === 'dark') { try { localStorage.setItem('pg-theme', theme); } catch { /* ignore */ } }
  const { initialTheme } = await import('./v2/ui.jsx');
  document.documentElement.dataset.theme = initialTheme();
  ReactDOM.createRoot(document.getElementById('root')).render(<V2 />);
}
boot();
