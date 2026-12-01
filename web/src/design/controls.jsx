// The Controls tab: the whole rack from one screen.
//
// Three rack-wide panels (watering automation, lighting, fans) and a row of
// per-shelf action buttons (water now, purge, drain, stop). Single source of
// truth: every rack-wide setting lives here and nowhere else; every
// per-shelf setting lives in Shelf Management's edit modal and nowhere else.
// `unit` and `actions` are useUnitState's state and actions: every field
// loads from the daemon and every button hits the API. `loadBox` reads the
// control box (live/bridges.js).
//
// Permissions follow the backend: canOperate = manual actions (lights, fans,
// water, drain, stop); canConfigure = schedules, rules and settings.
import React from 'react';
import { Confirm } from './modal.jsx';
import { fmtClock, fmtDateClock } from '../common/time.js';

const validHHMM = (v) => /^\d\d:\d\d$/.test(v || '');

// ---------- small parts ----------

function TimeRow({ label, sub, value, onChange, disabled }){
  return (
    <div className="ctrl-row">
      <div className="cl">{label}{sub && <small>{sub}</small>}</div>
      <input className="ctrl-time" type="time" step="60" value={value || ''} disabled={disabled} onChange={e=>onChange(e.target.value)}/>
    </div>
  );
}

// On / Off / Auto for a scheduled relay, in the paper style (lower-case
// labels). `override` is the live override or null (= following the
// schedule).
function ModeButtons({ override, onSet, disabled }){
  const cur = override ? override.mode : 'auto';
  return (
    <div className="seg">
      {['on','off','auto'].map(m=>(
        <button key={m} className={cur===m?'on':''} disabled={disabled} onClick={()=>onSet(m)}>{m}</button>
      ))}
    </div>
  );
}

function SaveRow({ dirty, valid, saving, saved, err, onSave, disabled, label='Save' }){
  return (
    <div className="ctrl-save">
      {err && <span className="fx-warn">{err}</span>}
      {!valid && dirty && <span className="fx-warn">Check the fields</span>}
      <button className="fx-btn primary" disabled={disabled||!dirty||!valid||saving} onClick={onSave}>
        {saving ? 'Saving…' : saved ? 'Saved ✓' : label}
      </button>
    </div>
  );
}

// Load-once-then-edit form state with dirty tracking.
export function useForm(initial){
  const [v, setV] = React.useState(initial);
  const [dirty, setDirty] = React.useState(false);
  const [saved, setSaved] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [err, setErr] = React.useState('');
  // A reload must never clobber an edit in progress.
  const dirtyRef = React.useRef(false);
  const load = React.useCallback((next) => { if (dirtyRef.current) return; setV(next); setDirty(false); setSaved(false); setErr(''); }, []);
  const set = (k, x) => { setV(p=>({...p,[k]:x})); dirtyRef.current = true; setDirty(true); setSaved(false); };
  const save = async (fn) => {
    setSaving(true); setErr('');
    try { await fn(v); dirtyRef.current = false; setDirty(false); setSaved(true); }
    catch(e){ setErr(e.message || 'save failed'); }
    finally { setSaving(false); }
  };
  return { v, set, load, dirty, saved, saving, err, save };
}

// ---------- rack-wide panels ----------

function SchedulePanel({ title, what, form, live, loaded, canSave, canManual, onManual, onSave }){
  const valid = validHHMM(form.v.on) && validHHMM(form.v.off) && form.v.on !== form.v.off;
  const relay = `relay ${live.on ? 'on' : 'off'}`;
  // Until the schedule has been read, say only what the relay is doing.
  const status = live.override
    ? `Forced ${live.override.mode}${live.override.until ? ' until ' + fmtClock(live.override.until) : ' until cleared'}`
      + (live.on !== (live.override.mode === 'on') ? ` · relay is ${live.on ? 'on' : 'off'}` : '')
    : !loaded ? 'Relay ' + (live.on ? 'on' : 'off')
    : form.v.enabled ? `Following schedule · ${relay}` : `Schedule disabled · ${relay}`;
  return (
    <div className="panel">
      <div className="ph"><div className="pt">{title}</div><div className="pm">Rack-wide</div></div>
      <div className="pb">
        <div className="ctrl-row">
          <div className="cl">Schedule<small>{!loaded ? 'Not read yet' : form.v.enabled ? 'Runs every day' : 'Off — relay only moves by hand'}</small></div>
          <div className="seg">
            <button className={loaded && form.v.enabled?'on':''} disabled={!canSave} onClick={()=>form.set('enabled',true)}>On</button>
            <button className={loaded && !form.v.enabled?'on':''} disabled={!canSave} onClick={()=>form.set('enabled',false)}>Off</button>
          </div>
        </div>
        <TimeRow label={`${what} on at`} value={form.v.on} onChange={v=>form.set('on',v)} disabled={!canSave}/>
        <TimeRow label={`${what} off at`} sub={form.v.on && form.v.off && form.v.off < form.v.on ? 'Spans midnight' : undefined} value={form.v.off} onChange={v=>form.set('off',v)} disabled={!canSave}/>
        <SaveRow dirty={form.dirty} valid={valid} saving={form.saving} saved={form.saved} err={form.err} disabled={!canSave} onSave={()=>onSave(form)}/>
        <div className="ctrl-row" style={{marginTop:4}}>
          <div className="cl">Manual<small>{status}</small></div>
          <ModeButtons override={live.override} onSet={onManual} disabled={!canManual}/>
        </div>
        <div className="ctrl-note">On / Off hold for two hours, then the schedule takes back over. Auto clears them now.</div>
      </div>
    </div>
  );
}

function AutomationPanel({ form, live, canEdit, canSave, onSave, onSetAutomation, onSetMaintenance }){
  const [confirm, setConfirm] = React.useState(null); // 'auto-on' | 'auto-off' | 'maint-on' | 'maint-off'
  const hasWindow = !!(form.v.start || form.v.end);
  const valid = (!hasWindow || (validHHMM(form.v.start) && validHHMM(form.v.end) && form.v.start !== form.v.end))
    && form.v.reservoirCutoff >= 5 && form.v.reservoirCutoff <= 60;
  const auto = live.automation || { enabled:false, window:null };
  const bodies = {
    'auto-on': ['Start watering automation', 'Moisture-triggered soaks will run on every enabled shelf, one shelf at a time, inside the watering window. Make sure every probe is seated in media first.', 'Start'],
    'auto-off': ['Stop watering automation', 'No soak will fire from the moisture rules until it is switched back on. Lights and fans keep their schedules; manual watering still works.', 'Stop'],
    'maint-on': ['Enter maintenance', 'Suspends irrigation automation while you work on the rack. Lighting and fans keep running; you can still water a shelf by hand.', 'Enter maintenance'],
    'maint-off': ['Leave maintenance', 'Irrigation automation resumes according to the automation switch above.', 'Resume'],
  };
  return (
    <div className="panel">
      <div className="ph"><div className="pt">Watering automation</div><div className="pm">Rack-wide</div></div>
      <div className="pb">
        <div className="ctrl-row">
          <div className="cl">Automation<small>{auto.enabled ? 'Running — soaks fire from the moisture rules' : 'Stopped — nothing waters by itself'}</small></div>
          <div className="seg">
            <button className={auto.enabled?'on':''} disabled={!canEdit} onClick={()=>!auto.enabled && setConfirm('auto-on')}>On</button>
            <button className={!auto.enabled?'on':''} disabled={!canEdit} onClick={()=>auto.enabled && setConfirm('auto-off')}>Off</button>
          </div>
        </div>
        <div className="ctrl-row">
          <div className="cl">Maintenance<small>{live.maintenance ? 'On — automation suspended for rack work' : 'Off — normal operation'}</small></div>
          <div className="seg">
            <button className={live.maintenance?'on':''} disabled={!canEdit} onClick={()=>!live.maintenance && setConfirm('maint-on')}>On</button>
            <button className={!live.maintenance?'on':''} disabled={!canEdit} onClick={()=>live.maintenance && setConfirm('maint-off')}>Off</button>
          </div>
        </div>
        <TimeRow label="Watering window opens" sub="Soaks may start from" value={form.v.start} onChange={v=>form.set('start',v)} disabled={!canSave}/>
        <TimeRow label="Watering window closes" sub={hasWindow ? 'No new soak after this' : 'Blank both for no window'} value={form.v.end} onChange={v=>form.set('end',v)} disabled={!canSave}/>
        <div className="ctrl-row">
          <div className="cl">Reservoir cutoff<small>Pump locks out below this level</small></div>
          <div style={{display:'flex',alignItems:'center',gap:10}}>
            <input className="ctrl-num" type="number" min={5} max={60} value={form.v.reservoirCutoff} disabled={!canSave} onChange={e=>form.set('reservoirCutoff',e.target.value==='' ? '' : +e.target.value)}/>
            <span className="cv" style={{minWidth:0}}><span>%</span></span>
          </div>
        </div>
        <SaveRow dirty={form.dirty} valid={valid} saving={form.saving} saved={form.saved} err={form.err} disabled={!canSave} onSave={()=>onSave(form)}/>
        <div className="ctrl-note">One shelf waters at a time; the pump runs for the whole soak, then the tray drains back.{live.lockouts && live.lockouts.length ? ' Lockouts: ' + live.lockouts.join(', ') + '.' : ''}</div>
      </div>
      {confirm && <Confirm title={bodies[confirm][0]} body={bodies[confirm][1]} confirmLabel={bodies[confirm][2]} danger={confirm==='auto-off'}
        onCancel={()=>setConfirm(null)}
        onConfirm={()=>{ const c=confirm; setConfirm(null);
          if(c==='auto-on') onSetAutomation(true); else if(c==='auto-off') onSetAutomation(false);
          else if(c==='maint-on') onSetMaintenance(true); else onSetMaintenance(false); }}/>}
    </div>
  );
}

// ---------- per-shelf actions ----------
// Actions only. A shelf's settings (band, soak, drain, gap, cap, species)
// are edited in one place — Shelf Management's edit modal — never here.

function ShelfActions({ shelves, canManual, onWater, onDrain, onPurge, onStop }){
  const [confirm, setConfirm] = React.useState(null); // zone key
  const rows = shelves.filter(x=>x.active || x.assigned);
  const target = rows.find(x=>x.zoneKey===confirm);
  return (
    <div className="panel">
      <div className="ph"><div className="pt">Shelves</div><div className="pm">Water by hand · settings live in Shelf Management</div></div>
      <div className="pb" style={{paddingTop:4,paddingBottom:4}}>
        {rows.length===0 && <div className="ctrl-note">No shelf assigned yet.</div>}
        {rows.map(x=>{
          // A queued shelf says so and can be cancelled (Stop dequeues it).
          const now = x.cycle ? `${x.cycle.state} · ${Math.round((x.cycle.duration||0)/60)} min`
            : x.queued ? `${x.queued.kind} queued${x.queued.behind ? ` · after Shelf ${x.queued.behind}` : ''}`
            : (x.probe ? `Probe ${x.moisture}%` : 'No probe reading');
          const waiting = !!x.cycle || !!x.queued;
          const purgeSec = x.raw.purgeSec || 0;
          return (
            <div className="ctrl-row" key={x.zoneKey}>
              <div className="cl"><b className="ctrl-shelfno">{x.n}</b> {x.species || 'Unassigned'}{x.speciesMore && x.speciesMore.length ? ' + ' + x.speciesMore.length + ' more' : ''}{x.latin ? <em className="ctrl-sp"> {x.latin}</em> : null}<small>{now}{x.status ? ' · '+x.status : ''}{!x.active ? ' · disabled' : ''}</small></div>
              <div className="ctrl-btns">
                <button className="fx-btn" disabled={!canManual || waiting || !x.active} onClick={()=>setConfirm(x.zoneKey)}>Water now</button>
                <button className="fx-btn" disabled={!canManual || waiting || !x.active || !purgeSec} title={purgeSec ? `Valve open ${purgeSec} s, pump off` : 'Purge is off for this shelf'} onClick={()=>onPurge(x.zoneKey)}>Purge</button>
                <button className="fx-btn" disabled={!canManual || waiting || !x.active} onClick={()=>onDrain(x.zoneKey)}>Drain</button>
                <button className="fx-btn danger" disabled={!canManual || !waiting} onClick={()=>onStop(x.zoneKey)}>{x.queued && !x.cycle ? 'Cancel' : 'Stop'}</button>
              </div>
            </div>
          );
        })}
      </div>
      {target && <Confirm title={`Water Shelf ${target.n} now`}
        body={`Run a full soak on Shelf ${target.n}${target.raw.durMin ? ` — ${target.raw.durMin} min with the pump on, then ${target.raw.drainMin||0} min drain back` : ''}? It runs now, outside the watering window, one shelf at a time.`}
        confirmLabel="Water now" onCancel={()=>setConfirm(null)} onConfirm={()=>{ const k=target.zoneKey; setConfirm(null); onWater(k); }}/>}
    </div>
  );
}

// ---- Control box ------------------------------------------------------------
// What the box itself reports: network, signal, build, uptime. Read-only, and
// only for signed-in people (the server refuses anyone else). Rows the box
// cannot supply are left out, never guessed.
// A length of time in seconds: '3 d 4 h', '2 h 5 min', 'Under a minute'.
const fmtUptime = (sec) => {
  if (sec == null) return '';
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  return d > 0 ? `${d} d ${h} h` : h > 0 ? `${h} h ${m} min` : m > 0 ? `${m} min` : 'Under a minute';
};
const signalWord = (dbm, pct) => {
  if (dbm != null) return dbm >= -60 ? 'Strong' : dbm >= -70 ? 'Good' : dbm >= -78 ? 'Weak' : 'Very weak';
  if (pct != null) return pct >= 70 ? 'Strong' : pct >= 50 ? 'Good' : pct >= 30 ? 'Weak' : 'Very weak';
  return '';
};
function BoxPanel({ load, signedIn }){
  const [box, setBox] = React.useState(null);
  const [err, setErr] = React.useState('');
  React.useEffect(() => {
    if (!signedIn) return undefined;
    let alive = true;
    const tick = () => load().then((b) => { if (alive) { setBox(b); setErr(''); } })
      .catch((e) => { if (alive) setErr(e.message || 'The box did not answer.'); });
    tick();
    const t = setInterval(tick, 30000);
    return () => { alive = false; clearInterval(t); };
  }, [load, signedIn]);
  const Row = ({ label, sub, value }) => (
    <div className="ctrl-row"><div className="cl">{label}{sub ? <small>{sub}</small> : null}</div><div className="cv box-cv">{value}</div></div>
  );
  const n = box && box.network;
  const sig = n && n.kind === 'wifi' ? signalWord(n.signal_dbm, n.signal_percent) : '';
  return (
    <div className="panel box-panel">
      <div className="ph"><div className="pt">Control box</div><div className="pm">{box && box.hostname ? box.hostname : 'Read-only'}</div></div>
      <div className="pb">
        {!signedIn && <div className="ctrl-note">Sign in to see the box’s network and build.</div>}
        {signedIn && !box && !err && <div className="ctrl-note">Asking the box…</div>}
        {signedIn && err && !box && <div className="ctrl-note">{err}</div>}
        {box && <>
          {n
            ? <Row label="Network" sub={n.kind === 'wifi' ? 'Wi-Fi' : 'Cable'} value={n.name || n.interface}/>
            : <Row label="Network" sub="Not reported by this box" value="—"/>}
          {n && n.kind === 'wifi' && sig && <Row label="Signal" sub={[n.signal_dbm != null ? n.signal_dbm + ' dBm' : '', n.signal_percent != null ? n.signal_percent + '%' : ''].filter(Boolean).join(' · ')} value={sig}/>}
          {n && n.address && <Row label="Address" sub="On the home network" value={n.address}/>}
          <Row label="Build" sub={box.installed_at ? 'Installed ' + fmtDateClock(box.installed_at) : (box.simulation ? 'Simulator' : '')} value={(box.build || '').split('-')[0] || '—'}/>
          <Row label="Controller running" sub="Since its last restart or update" value={fmtUptime(box.daemon_uptime_seconds)}/>
          {box.host_uptime_seconds != null && <Row label="Box powered on" sub="Since its last boot" value={fmtUptime(box.host_uptime_seconds)}/>}
          {box.cpu_temp_c != null && <Row label="Processor" sub="Temperature" value={Math.round(box.cpu_temp_c) + ' °C'}/>}
          {box.disk_free_bytes != null && <Row label="Storage free" sub={box.disk_size_bytes ? 'Of ' + (box.disk_size_bytes / 1e9).toFixed(0) + ' GB' : ''} value={(box.disk_free_bytes / 1e9).toFixed(1) + ' GB'}/>}
        </>}
      </div>
    </div>
  );
}

// ---------- the tab ----------

const EMPTY_SCHEDULE = { enabled:false, on:'', off:'' };

export function ControlsTab({ access, unit, actions, loadBox }){
  const canManual = access.canOperate;
  const canEdit = access.canConfigure;
  const { rack } = unit;

  // The forms start empty and fill from the controller. If the read fails
  // they stay empty, the tab says so, and Save stays off: built-in values are
  // never shown as if they were the rack's settings. Opening the tab again
  // reads them again.
  const lights = useForm(EMPTY_SCHEDULE);
  const fans = useForm(EMPTY_SCHEDULE);
  const auto = useForm({ start:'', end:'', reservoirCutoff:'' });
  const [loaded, setLoaded] = React.useState(false);
  const [loadErr, setLoadErr] = React.useState('');

  // Rack-wide values load once when the tab opens (actions.loadRack is
  // stable), and a load never overwrites an edit in progress.
  const { loadRack: readRack, applyRack } = actions;
  const loadRack = React.useCallback(()=>{
    readRack().then(r=>{
      if(r.lights) lights.load({ enabled: r.lights.enabled !== false, on: r.lights.on || '', off: r.lights.off || '' });
      if(r.fans) fans.load({ enabled: r.fans.enabled !== false, on: r.fans.on || '', off: r.fans.off || '' });
      auto.load({ start: r.window ? r.window.start : '', end: r.window ? r.window.end : '', reservoirCutoff: r.reservoirCutoff });
      setLoaded(true); setLoadErr('');
    }).catch((e)=>{
      setLoadErr('Could not read the rack settings' + (e.message ? ': ' + e.message : '') + '. Nothing can be saved until they load; open the Controls tab again to retry.');
    });
  }, [readRack, lights.load, fans.load, auto.load]);
  React.useEffect(()=>{ loadRack(); }, [loadRack]);

  const saveSched = (which) => (form) => form.save(v => applyRack({ [which]: { enabled: v.enabled, on: v.on, off: v.off } }));
  const saveAuto = (form) => form.save(v => applyRack({
    window: (v.start && v.end) ? { start: v.start, end: v.end } : { start:'', end:'' },
    reservoirCutoff: v.reservoirCutoff,
  }));
  const canSave = canEdit && loaded;

  return (
    <div>
      <div className="db-h">
        <div className="ttl">Rack Controls</div>
        <div className="sub">Rack-wide schedules and automation · water a shelf by hand</div>
      </div>
      {!canManual && <div className="ro-note">Read-only — sign in as a Grower to run things by hand, or as a Steward to change schedules and settings.</div>}
      {canManual && !canEdit && <div className="ro-note">Grower: manual controls are live. Schedules and settings need a Steward.</div>}
      {loadErr && <div className="ro-note">{loadErr}</div>}
      <div className="ctrl-grid3">
        <AutomationPanel form={auto} live={unit} canEdit={canEdit} canSave={canSave} onSave={saveAuto}
          onSetAutomation={actions.setAutomation} onSetMaintenance={actions.setMaintenance}/>
        <SchedulePanel title="Lighting" what="Lights" form={lights} live={{on:rack.lightOn, override:rack.lightOverride}}
          loaded={loaded} canSave={canSave} canManual={canManual} onManual={actions.lights} onSave={saveSched('lights')}/>
        <SchedulePanel title="Circulation fans" what="Fans" form={fans} live={{on:rack.fanOn, override:rack.fanOverride}}
          loaded={loaded} canSave={canSave} canManual={canManual} onManual={actions.fans} onSave={saveSched('fans')}/>
      </div>
      <ShelfActions shelves={unit.shelves} canManual={canManual} onWater={actions.water} onDrain={actions.drain} onPurge={actions.purge} onStop={actions.stop}/>
      <BoxPanel load={loadBox} signedIn={access.signedIn}/>
    </div>
  );
}
