// Design harness: renders the design components with demo data and no live
// event stream, so headless Chrome can screenshot them (the app's SSE stream
// hangs headless capture). Not shipped; used only for visual iteration.
//   /preview.html            → the Assign/Edit modal (edit mode)
//   /preview.html#assign     → the modal in assign (new) mode
//   /preview.html#dash       → the dashboard (any hash below picks a tab)
//   /preview.html#touch...   → the rack face (variants below)
// The demo shelves are built by the live adapter from fixture API responses,
// so they have exactly the shape the live unit produces.
import React from 'react';
import ReactDOM from 'react-dom/client';
import './design/pgui.css';
import { AssignModal } from './design/flows.jsx';
import { Dashboard } from './design/dashboard.jsx';
import { PlatesFace } from './design/rack/plates-face.jsx';
import { buildShelves } from './live/adapter.js';
import { buildProfileFields } from './live/storedSettings.js';
import { toSession } from './common/roles.js';
import { RACK } from './common/status.js';

// A catalog carrying every field the live buildSpeciesCatalog adds (id and
// the EC/temperature band defaults), so the modal behaves as in production.
const demoCatalog = [
  { id:'TADI', species:'Bald Cypress', tag:'TAXODIUM DISTICHUM', hab:'Wetland margin', lo:60, hi:78, ecLo:500, ecHi:1500, tempLo:68, tempHi:78, stripe:'var(--river)' },
  { id:'QUMA', species:'Bur Oak',      tag:'QUERCUS MACROCARPA',  hab:'Upland edge',   lo:45, hi:65, ecLo:600, ecHi:1600, tempLo:66, tempHi:80, stripe:'var(--sage)' },
  { id:'ULCR', species:'Cedar Elm',    tag:'ULMUS CRASSIFOLIA',   hab:'Upland tree',   lo:48, hi:68, ecLo:700, ecHi:1700, tempLo:66, tempHi:78, stripe:'var(--sage-deep)' },
];

// Profiles in the bridge's shape (live/bridges.js profiles), decoded by the
// live adapter from stored settings.
const demoProfiles = {
  list: (id) => Promise.resolve([
    { id:1, speciesId:id, stage:'Cuttings', name:'Bald Cypress · Cuttings',
      fields: buildProfileFields({ moisture:{trigger_below:58,recovered_above:72,run_duration_seconds:300,drain_seconds:300,minimum_interval_minutes:240,max_cycles_per_day:4}, ec:{min:500,max:1500}, temp:{min:68,max:78} }) },
    { id:2, speciesId:id, stage:'Seeds', name:'Bald Cypress · Seeds',
      fields: buildProfileFields({ ec:{min:600,max:1600}, temp:{min:70,max:80} }) },
  ]),
  create: () => Promise.resolve({ id:99 }),
  update: (id) => Promise.resolve({ id }),
};

const editInitial = { species:'Bald Cypress', speciesList:[{ name:'Bald Cypress', latin:'TAXODIUM DISTICHUM' }], lo:60, hi:78, durMin:5, drainMin:5,
  ecLo:500, ecHi:1500, tempLo:68, tempHi:78, stage:'Cuttings', profileId:1, minIntervalMin:240, maxCycles:4 };

// ---- fixture API responses -----------------------------------------------------
const now = Date.now();
const fresh = new Date(now - 30e3).toISOString();
const todayAt = (h, m) => { const d = new Date(); d.setHours(h, m, 0, 0); return d.toISOString(); };
const fToC = (f) => (f - 32) * 5 / 9;

function demoShelves({ twoSpecies = false, draining = false, maintenance = false } = {}) {
  const zone = (k, over) => ({ zone_key: k, name: 'Shelf ' + k.slice(5), soil_sensor_key: `soil_${k}_moisture`, ...over });
  const zones = [
    zone('zone_1', { enabled: true, latest: { moisture: 68, read_at: fresh },
      last_watering: { started_at: todayAt(14, 32), actual_duration_seconds: 144 },
      config: { species_category: 'riparian', ec_min: 500, ec_max: 1500, temp_min_f: 68, temp_max_f: 78, purge_seconds: 60, drain_seconds: 300,
        species_list: [{ name: 'Bald Cypress', latin: 'Taxodium distichum' }].concat(twoSpecies ? [{ name: 'Possumhaw Holly', latin: 'Ilex decidua' }] : []) } }),
    zone('zone_2', { enabled: true, latest: { moisture: 52, read_at: fresh },
      last_watering: { started_at: todayAt(9, 5), actual_duration_seconds: 186 },
      config: { species_category: 'nurse', ec_min: 600, ec_max: 1600, temp_min_f: 70, temp_max_f: 80,
        species_list: [{ name: 'Possumhaw Holly', latin: 'Ilex decidua' }] } }),
    zone('zone_3', { enabled: false, config: { species_category: 'grass', species_list: [{ name: 'Switchgrass', latin: 'Panicum virgatum' }] } }),
    zone('zone_4', { enabled: false, config: {} }),
  ];
  const rule = (lo, hi) => ({ trigger_below: lo, recovered_above: hi, run_duration_seconds: 300, minimum_interval_minutes: 240, max_cycles_per_day: 4 });
  const rules = { zone_2: rule(58, 74), zone_3: rule(62, 80) };
  if (!twoSpecies) rules.zone_1 = rule(60, 78);
  const probe = (k, f, ec) => ({ measurements: [
    { name: 'temperature', sensor_key: `soil_${k}_temperature`, value: fToC(f) },
    { name: 'ec', sensor_key: `soil_${k}_ec`, value: ec },
  ] });
  return buildShelves({
    zonesResp: { zones, engine: draining ? { active_cycle: { zone_key: 'zone_1', state: 'draining', duration_seconds: 300 } } : {} },
    sensorsResp: { sensors: [probe('zone_1', 74, 1150), probe('zone_2', 76, 1320)] },
    rules,
    maintenance,
  });
}

const demoLog = [
  { ts:'06/21/26 14:33', ev:'Target moisture reached', em:'SHELF 02 · 57%', sev:'var(--sage)' },
  { ts:'06/21/26 14:32', ev:'Shelf 02 watered — pump cycle 45s', em:'SHELF 02 · 42% → 57%', sev:'var(--river)' },
  { ts:'06/21/26 12:10', ev:'Lighting period began', em:'SHELF 03 · PHOTOPERIOD 06:30', sev:'var(--ochre)' },
  { ts:'06/21/26 11:48', ev:'Shelf 03 watered — scheduled', em:'SHELF 03 · 64% → 71%', sev:'var(--river)' },
  { ts:'06/21/26 08:02', ev:'Reservoir refilled to 78%', em:'RESERVOIR · +120 L', sev:'var(--sage)' },
  { ts:'06/20/26 17:18', ev:'Sensor recovered', em:'SHELF 03 · MOISTURE PROBE', sev:'var(--sage)' },
];

const done = () => Promise.resolve(true);
const rack = { lightOn:true, lightOverride:null, lightSchedule:{ on:'06:00', off:'19:00' }, fanOn:false, fanOverride:null, pumpOn:false };

// useUnitState's actions, as stand-ins: every command succeeds and does
// nothing; the rack settings are fixed.
const demoActions = {
  water: done, drain: done, purge: done, stop: done, lights: done, fans: done,
  setAutomation: done, emergencyStop: done, shutdown: done, safetyReset: done, setMaintenance: done,
  setShelfEnabled: done, unassign: done, assign: done, dismissToast: () => {}, refresh: done,
  loadRack: () => Promise.resolve({ lights:{ enabled:true, on:'07:30', off:'17:05' }, fans:{ enabled:true, on:'13:30', off:'15:00' }, window:{ start:'07:45', end:'11:00' }, reservoirCutoff:20 }),
  applyRack: () => Promise.resolve(),
};

// The stores and hooks the live build passes, as empty stand-ins.
const none = (key) => () => Promise.resolve(key ? { [key]: [] } : []);
const demoStores = {
  batches: { list: none(), get: none(), create: none(), update: none(), log: none(), exportUrls: { batches: '#', log: '#' }, shelves: [] },
  profiles: demoProfiles,
  loadBox: () => Promise.reject(new Error('No control box in the preview.')),
};
const demoPush = { supported: false, signedIn: true, categories: [] };
const demoSeries = (period) => Promise.resolve({ range: { fromMs: Date.now() - 24 * 3600e3, toMs: Date.now() }, perShelf: [], water: new Array(14).fill(0), adherence: [], errors: 0 });

const hash = (typeof location !== 'undefined' ? location.hash : '').replace('#','');

function App(){
  // Rack face (dark instrument), 880×528 canvas. #touch = overview,
  // #touch-detail = a shelf's detail view (where disable/maintenance live).
  //   #touch-home-maint  = three plates, maintenance and a toast
  //   #touch-busy        = detail while Draining (the Stop row)
  //   #touch-offline     = detail while the controller is offline
  //   #touch-locked      = home with a safety lockout in the header
  if (hash.startsWith('touch')) {
    const three = (opts) => demoShelves({ twoSpecies:true, ...opts }).slice(0,3);
    const variants = {
      'touch':            { shelves:three(), rackStatus:RACK.OPERATIONAL },
      'touch-detail':     { shelves:three({ maintenance:true }), rackStatus:RACK.OPERATIONAL, maintenance:true, initialOpen:'01' },
      'touch-maint':      { shelves:three({ maintenance:true }), rackStatus:RACK.MAINTENANCE, maintenance:true, initialOpen:'01' },
      'touch-home-maint': { shelves:three({ maintenance:true }), rackStatus:RACK.MAINTENANCE, maintenance:true, toast:{text:'Water: pump is locked out: pump_max_runtime', at:0} },
      'touch-busy':       { shelves:three({ draining:true }), rackStatus:RACK.DRAINING, initialOpen:'01' },
      'touch-offline':    { shelves:three(), rackStatus:RACK.OPERATIONAL, connection:'offline', initialOpen:'01', lastSync:'14:21' },
      'touch-locked':     { shelves:three(), rackStatus:RACK.LOCKED_OUT, lockouts:['pump_max_runtime'], reservoirOnline:false },
    };
    const v = variants[hash] || variants.touch;
    return (
      <div style={{width:880, height:528, background:'#14110C'}}>
        <PlatesFace shelves={v.shelves} reservoir={78} reservoirCutoff={20} reservoirOnline={v.reservoirOnline!==false} rackStatus={v.rackStatus}
          lockouts={v.lockouts||[]} toast={v.toast||null} lastSync={v.lastSync||'14:32'}
          clock="14:32" day="07 / 09 / 26" theme="dark" rack={rack}
          maintenance={!!v.maintenance} initialOpen={v.initialOpen||null}
          onWater={done} onDrain={done} onPurge={done} onStop={done} onShutdown={done} onSafetyReset={done}
          onLight={done} onFan={done} onThemeToggle={()=>{}} onDismissToast={()=>{}}
          onSetMaintenance={done} onSetEnabled={done} connection={v.connection||'online'} />
      </div>
    );
  }
  // Any hash except '' (edit modal) or 'assign' (new modal) renders the
  // dashboard; the Dashboard's own initialTab reads the hash so #shelves,
  // #environmental, #controls, #dashboard land on the right tab.
  //   #dash-estop = the e-stop banner, a toast and the lockout status
  if (hash && hash !== 'assign') {
    const estop = hash === 'dash-estop';
    const unit = {
      shelves: demoShelves(), species: demoCatalog, reservoir: 78, reservoirOnline: !estop, reservoirCutoff: 20,
      rackStatus: estop ? RACK.FAULT : RACK.OPERATIONAL, lockouts: [], latched: [], estop, rack, log: demoLog,
      connection: 'online', lastSync: '14:21', maintenance: false, automation: { enabled: false, window: { start: '07:45', end: '11:00' } },
      toast: estop ? { text: 'Water: sign in required to control the unit', at: 0 } : null,
    };
    return (
      <div className="live-db">
        <Dashboard unit={unit} actions={demoActions} alerts={[]} onAck={()=>{}} onAckAll={()=>{}}
          session={toSession({ username:'Steward', role:'admin' })} onSignIn={()=>{}} onSignOut={()=>{}}
          push={demoPush} getSeries={demoSeries} loadHistory={()=>Promise.resolve(demoLog)} stores={demoStores} />
      </div>
    );
  }
  const assignMode = hash === 'assign';
  return (
    <div style={{minHeight:'100vh', background:'#ECE3CE'}}>
      <AssignModal shelfN="01" catalog={demoCatalog} initial={assignMode ? null : editInitial} profiles={demoProfiles}
        onAssign={()=>{}} onClose={()=>{}} onClear={()=>{}} onDisable={()=>{}} />
    </div>
  );
}

document.body.style.margin = '0';
document.body.style.background = '#ECE3CE';
ReactDOM.createRoot(document.getElementById('root')).render(<App />);
