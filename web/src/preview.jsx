// Design harness: renders the screens with demo data and NO live event stream
// or network calls, so headless Chrome can screenshot them. Not shipped.
//
// Control center (v2), with the page in the hash like the real app:
//   /preview.html?role=Steward&theme=dark#rack
//   /preview.html?role=Grower&theme=light#shelf-1
//   ?role=  Steward | Grower | Viewer | (empty: signed out)
//   ?scene= normal | trouble   (e-stop, latched lockout, maintenance, queued, ...)
//   ?online=0                   (the controller out of reach)
//   ?cameras= on | none | down  (the shelf-camera add-on)
// Touch face (dark instrument, 880×528): #touch, #touch-detail, #touch-maint,
//   #touch-home-maint, #touch-busy, #touch-offline, #touch-locked.
import React from 'react';
import ReactDOM from 'react-dom/client';
import { PlatesFace } from './design/rack/plates-face.jsx';
import { buildShelves } from './live/adapter.js';
import { RACK } from './common/status.js';
import { App } from './v2/App.jsx';
import { useDemoUnit } from './v2/demo.js';

const hash = (typeof location !== 'undefined' ? location.hash : '').replace('#', '');
const q = new URLSearchParams(typeof location !== 'undefined' ? location.search : '');

// The touch face's shelves, built by the live adapter from fixture API
// responses so they have exactly the shape the live unit produces.
const fresh = new Date(Date.now() - 30e3).toISOString();
const todayAt = (h, m) => { const d = new Date(); d.setHours(h, m, 0, 0); return d.toISOString(); };
const fToC = (f) => (f - 32) * 5 / 9;
function touchShelves({ draining = false, maintenance = false } = {}) {
  const zone = (k, over) => ({ zone_key: k, name: 'Shelf ' + k.slice(5), soil_sensor_key: `soil_${k}_moisture`, ...over });
  const zones = [
    zone('zone_1', { enabled: true, latest: { moisture: 68, read_at: fresh }, last_watering: { started_at: todayAt(14, 32), actual_duration_seconds: 144 },
      config: { species_category: 'riparian', ec_min: 500, ec_max: 1500, temp_min_f: 68, temp_max_f: 78, purge_seconds: 60, drain_seconds: 300,
        species_list: [{ name: 'Bald Cypress', latin: 'Taxodium distichum' }, { name: 'Possumhaw Holly', latin: 'Ilex decidua' }] } }),
    zone('zone_2', { enabled: true, latest: { moisture: 52, read_at: fresh }, last_watering: { started_at: todayAt(9, 5), actual_duration_seconds: 186 },
      config: { species_category: 'nurse', ec_min: 600, ec_max: 1600, temp_min_f: 70, temp_max_f: 80, species_list: [{ name: 'Possumhaw Holly', latin: 'Ilex decidua' }] } }),
    zone('zone_3', { enabled: false, config: { species_category: 'grass', species_list: [{ name: 'Switchgrass', latin: 'Panicum virgatum' }] } }),
  ];
  const rule = (lo, hi) => ({ trigger_below: lo, recovered_above: hi, run_duration_seconds: 300, minimum_interval_minutes: 240, max_cycles_per_day: 4 });
  const probe = (k, f, ec) => ({ measurements: [
    { name: 'temperature', sensor_key: `soil_${k}_temperature`, value: fToC(f) }, { name: 'ec', sensor_key: `soil_${k}_ec`, value: ec }] });
  return buildShelves({
    zonesResp: { zones, engine: draining ? { active_cycle: { zone_key: 'zone_1', state: 'draining', duration_seconds: 300 } } : {} },
    sensorsResp: { sensors: [probe('zone_1', 74, 1150), probe('zone_2', 76, 1320)] },
    rules: { zone_2: rule(58, 74), zone_3: rule(62, 80) },
    maintenance,
  });
}

function Touch() {
  const done = () => Promise.resolve(true);
  const rack = { lightOn: true, lightOverride: null, lightSchedule: { on: '06:00', off: '19:00' }, fanOn: false, fanOverride: null, pumpOn: false };
  const variants = {
    touch: { shelves: touchShelves(), rackStatus: RACK.OPERATIONAL },
    'touch-detail': { shelves: touchShelves({ maintenance: true }), rackStatus: RACK.OPERATIONAL, maintenance: true, initialOpen: '01' },
    'touch-maint': { shelves: touchShelves({ maintenance: true }), rackStatus: RACK.MAINTENANCE, maintenance: true, initialOpen: '01' },
    'touch-home-maint': { shelves: touchShelves({ maintenance: true }), rackStatus: RACK.MAINTENANCE, maintenance: true, toast: { text: 'Water: pump is locked out: pump_max_runtime', at: 0 } },
    'touch-busy': { shelves: touchShelves({ draining: true }), rackStatus: RACK.DRAINING, initialOpen: '01' },
    'touch-offline': { shelves: touchShelves(), rackStatus: RACK.OPERATIONAL, connection: 'offline', initialOpen: '01', lastSync: '14:21' },
    'touch-locked': { shelves: touchShelves(), rackStatus: RACK.LOCKED_OUT, lockouts: ['pump_max_runtime'], reservoirOnline: false },
  };
  const v = variants[hash] || variants.touch;
  return (
    <div style={{ width: 880, height: 528, background: '#14110C' }}>
      <PlatesFace shelves={v.shelves} reservoir={78} reservoirCutoff={20} reservoirOnline={v.reservoirOnline !== false} rackStatus={v.rackStatus}
        lockouts={v.lockouts || []} toast={v.toast || null} lastSync={v.lastSync || '14:32'}
        clock="14:32" day="07 / 09 / 26" theme="dark" rack={rack}
        maintenance={!!v.maintenance} initialOpen={v.initialOpen || null}
        onWater={done} onDrain={done} onPurge={done} onStop={done} onShutdown={done} onSafetyReset={done}
        onLight={done} onFan={done} onThemeToggle={() => {}} onDismissToast={() => {}}
        onSetMaintenance={done} onSetEnabled={done} connection={v.connection || 'online'} />
    </div>
  );
}

function V2() {
  const role = q.has('role') ? q.get('role') : 'Steward';
  const unit = useDemoUnit({ role: role || null, scene: q.get('scene') || 'normal', online: q.get('online') !== '0', cameras: q.get('cameras') || 'on' });
  return <App unit={unit} />;
}

async function boot() {
  if (hash.startsWith('touch')) {
    await import('./design/pgui.css');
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
