// The dashboard's modal flows: shelf assignment and quick edit, the offline,
// e-stop and maintenance banners, alerts and notifications, and the event
// history with its CSV export. The modal and form parts they are built from
// are in modal.jsx. All paper styling lives in pgui.css (.fx-* / .asg-* /
// .al-* ...).
import React from 'react';
import { Modal, NumField, RangeField } from './modal.jsx';
import { PERIOD_NAMES, DEFAULT_PERIOD } from '../common/time.js';
import { ASSIGN_DEFAULTS } from '../common/shelfSettings.js';

/* ============ SHELF ASSIGNMENT / QUICK EDIT ============ */

// Propagation-stage presets; free text is allowed too.
const STAGE_PRESETS = ['Seeds','Seedlings','Cuttings','Trimmings','Suckers','Saplings'];

// The editable settings, in the modal's units (minutes, seconds, %VWC,
// µS/cm, °F): from the shelf being edited, else the species and the
// defaults in common/shelfSettings.js. Drain-back holds the valve open after
// the pump stops; the post-drain purge re-opens it once more, pump off, to
// clear water that trickles out of the pots (0 s turns it off). The
// cooldown and daily cap are carried so a saved profile round-trips fully.
function fieldsFrom(initial, sp){
  const has = (k)=> initial && initial[k]!=null;
  const pick = (k, dflt)=> has(k) ? initial[k] : dflt;
  return {
    lo: initial ? initial.lo : sp.lo,
    hi: initial ? initial.hi : sp.hi,
    durMin: initial && initial.durMin ? initial.durMin : ASSIGN_DEFAULTS.durMin,
    drainMin: pick('drainMin', ASSIGN_DEFAULTS.drainMin),
    purgeAfterMin: pick('purgeAfterMin', ASSIGN_DEFAULTS.purgeAfterMin),
    purgeSec: pick('purgeSec', ASSIGN_DEFAULTS.purgeSec),
    ecLo: pick('ecLo', sp.ecLo),
    ecHi: pick('ecHi', sp.ecHi),
    tempLo: pick('tempLo', sp.tempLo),
    tempHi: pick('tempHi', sp.tempHi),
    minIntervalMin: pick('minIntervalMin', ASSIGN_DEFAULTS.minIntervalMin),
    maxCycles: pick('maxCycles', ASSIGN_DEFAULTS.maxCycles),
  };
}

// Assignment and quick-edit share this modal, laid out in labelled sections:
// Specimen & Profile · Watering · Monitoring targets. A shelf may carry any
// number of species; the first drives the profile and the bands. `catalog`
// is the species register (useUnitState state.species). With a `profiles`
// bridge ({list, create, update}, live/bridges.js) the modal also picks and
// saves species profiles; a profile's `fields` are in the modal's own
// field names. onAssign(fields), onClear() and onDisable() act on this
// shelf.
export function AssignModal({ shelfN, catalog, onAssign, onClose, initial, onClear, onDisable, profiles }){
  const cat = catalog || [];
  if(!cat.length) {
    return (
      <Modal title={initial ? 'Edit Shelf' : 'Assign Specimen'} tag={'Shelf ' + shelfN} onClose={onClose} maxWidth="640px"
        footer={<React.Fragment><span className="note"></span><button className="fx-btn" onClick={onClose}>Close</button></React.Fragment>}>
        <div className="fx-latin">Species list unavailable. The controller has not sent its species register yet; close this and try again in a moment.</div>
      </Modal>
    );
  }
  return <AssignForm cat={cat} shelfN={shelfN} onAssign={onAssign} onClose={onClose} initial={initial} onClear={onClear} onDisable={onDisable} profiles={profiles}/>;
}

function AssignForm({ cat, shelfN, onAssign, onClose, initial, onClear, onDisable, profiles }){
  const findIdx = (name)=>{ const k=cat.findIndex(s=>s.species===name); return k<0?0:k; };
  const [i, setI] = React.useState(initial && initial.species ? findIdx(initial.species) : 0);
  // Other species on the shelf, after the first. Each is { name, latin };
  // catalog species and typed-in ones alike, so a species that is not in the
  // catalog survives an edit.
  const initialOthers = ()=>{
    const list = initial && initial.speciesList ? initial.speciesList.slice(1) : [];
    return list.map(x=>{ const c=cat.find(s=>s.species===x.name); return { name: x.name, latin: x.latin || (c ? c.tag : '') }; });
  };
  const [others, setOthers] = React.useState(initialOthers);
  const [addPick, setAddPick] = React.useState(-1);
  const [typed, setTyped] = React.useState(null); // { name, latin } while typing a species not in the catalog
  const sp = cat[i];
  const otherSp = others.filter(x=>x.name!==sp.species);
  const hasOther = (name)=> others.some(x=>x.name.toLowerCase()===String(name).toLowerCase());
  const addTyped = ()=>{
    const name=(typed && typed.name || '').trim();
    if(!name || hasOther(name) || name===sp.species){ setTyped(null); return; }
    setOthers(o=>o.concat([{ name, latin: (typed.latin||'').trim().toUpperCase() }])); setTyped(null);
  };
  const [f, setF] = React.useState(()=>fieldsFrom(initial, sp));
  // set('lo') is a setter for one field; it takes a value or an updater.
  const set = (k)=>(v)=>setF(p=>({ ...p, [k]: typeof v==='function' ? v(p[k]) : v }));
  const [profList,setProfList] = React.useState([]);
  const [profErr,setProfErr] = React.useState('');
  const [profId,setProfId] = React.useState(initial && initial.profileId ? initial.profileId : 0);
  const [stage,setStage] = React.useState(initial && initial.stage ? initial.stage : '');
  const [customStage,setCustomStage] = React.useState(!!(initial && initial.stage && !STAGE_PRESETS.includes(initial.stage)));
  const [profName,setProfName] = React.useState('');
  const [showSave,setShowSave] = React.useState(false);
  const [saveMsg,setSaveMsg] = React.useState('');

  // A species from outside the register has no id and so no profiles.
  const readProfiles = React.useCallback((isAlive = ()=>true)=>{
    setProfErr('');
    if(!sp.id){ setProfList([]); return; }
    profiles.list(sp.id).then(list=>{ if(isAlive()) setProfList(list); })
      .catch(e=>{ if(isAlive()){ setProfList([]); setProfErr('Could not read the saved profiles: ' + (e.message || 'no reply')); } });
  }, [sp.id, profiles]);
  React.useEffect(()=>{
    let alive=true;
    readProfiles(()=>alive);
    return ()=>{ alive=false; };
  }, [readProfiles]);

  const applyProfile = (p)=>{
    setProfId(p.id);
    setStage(p.stage||''); setCustomStage(!!(p.stage && !STAGE_PRESETS.includes(p.stage)));
    setF(x=>({ ...x, ...p.fields }));
  };
  const onPickProfile = (id)=>{ if(!id){ setProfId(0); return; } const p=profList.find(x=>x.id===id); if(p) applyProfile(p); };
  const onPickStage = (v)=>{ if(v==='__custom'){ setCustomStage(true); } else { setCustomStage(false); setStage(v); } };

  const pick = k => { const s=cat[k]; setI(k);
    setF(x=>({ ...x, lo:s.lo, hi:s.hi, ecLo:s.ecLo, ecHi:s.ecHi, tempLo:s.tempLo, tempHi:s.tempHi })); setProfId(0); };

  const bandOk = f.lo < f.hi, ecOk = f.ecLo < f.ecHi, tempOk = f.tempLo < f.tempHi;
  const allOk = bandOk && ecOk && tempOk;
  const editing = !!initial;
  const appliedProf = profList.find(p=>p.id===profId);

  const doSaveNew = ()=>{
    if(!allOk) { setSaveMsg('Fix the ranges first'); return; }
    const name = (profName||'').trim() || `${sp.species}${stage?' · '+stage:''}`;
    profiles.create({ speciesId: sp.id, stage, name, fields: f })
      .then(p=>{ setProfId(p.id); setSaveMsg('Saved “'+name+'”'); setShowSave(false); readProfiles(); })
      .catch(e=>setSaveMsg(e.message||'save failed'));
  };
  const doUpdate = ()=>{
    if(!appliedProf) return;
    if(!allOk) { setSaveMsg('Fix the ranges first'); return; }
    profiles.update(appliedProf.id, { name: appliedProf.name, stage, fields: f })
      .then(()=>{ setSaveMsg('Updated “'+appliedProf.name+'”'); setShowSave(false); readProfiles(); })
      .catch(e=>setSaveMsg(e.message||'update failed'));
  };

  // The fields useUnitState.assign reads.
  const submit = () => { if(!allOk) return;
    onAssign({
      speciesList: [{ name: sp.species, latin: sp.tag }].concat(otherSp.map(s=>({ name: s.name, latin: s.latin }))),
      ...f,
      speciesId: sp.id, profileId: appliedProf?appliedProf.id:0, profileName: appliedProf?appliedProf.name:'', stage,
    });
  };
  return (
    <Modal title={editing?'Edit Shelf':'Assign Specimen'} tag={'Shelf ' + shelfN} onClose={onClose} maxWidth="640px"
      footer={<React.Fragment>
        {/* Clearing the bay also disables its sensors and valve; disabling
            pauses the shelf without clearing the specimen. Both are logged. */}
        {editing && onClear && <button className="fx-btn danger" onClick={onClear}>Clear Bay</button>}
        {editing && onDisable && <button className="fx-btn" onClick={onDisable}>Disable Shelf</button>}
        <span className="note"></span>
        <button className="fx-btn" onClick={onClose}>Cancel</button>
        <button className="fx-btn primary" onClick={submit} disabled={!allOk}>{editing?'Save Changes':'Assign & Activate'}</button>
      </React.Fragment>}>
        {/* ── SPECIMEN & PROFILE ─────────────────────────────── */}
        <div className="asg-sec first">Specimen &amp; Profile</div>
        <div className="fx-2">
          <div className="fx-field">
            <div className="fx-k">Specimen · native catalog</div>
            <select className="fx-select" value={i} onChange={e=>pick(+e.target.value)}>
              {cat.map((s,k)=><option key={k} value={k}>{s.species} — {s.latin || s.tag}</option>)}
            </select>
            <div className="fx-latin"><em style={{textTransform:'capitalize'}}>{sp.tag.toLowerCase()}</em> &middot; {sp.hab}</div>
          </div>
          <div className="fx-field">
            <div className="fx-k">Other species on this shelf · optional</div>
            {otherSp.length > 0 && (
              <div className="asg-others">
                {otherSp.map((s)=>(
                  <span key={s.name} className="asg-chip" title={s.latin || ''}>{s.name}
                    <button type="button" aria-label={'Remove '+s.name} onClick={()=>setOthers(o=>o.filter(x=>x.name!==s.name))}>&times;</button>
                  </span>
                ))}
              </div>
            )}
            <select className="fx-select" value={addPick} onChange={e=>{ const k=+e.target.value;
              if(k===-2){ setTyped({ name:'', latin:'' }); }
              else if(k>=0 && k!==i && !hasOther(cat[k].species)) setOthers(o=>o.concat([{ name: cat[k].species, latin: cat[k].tag }]));
              setAddPick(-1); }}>
              <option value={-1}>{otherSp.length ? 'Add another species…' : 'Add a species…'}</option>
              {cat.map((s,k)=> k===i || hasOther(s.species) ? null : <option key={k} value={k}>{s.species} — {s.latin || s.tag}</option>)}
              <option value={-2}>Not in the catalog — type a name…</option>
            </select>
            {typed && (
              <div className="asg-typed">
                <input className="asg-input" placeholder="Common name" value={typed.name} autoFocus
                  onChange={e=>setTyped({ ...typed, name: e.target.value })} onKeyDown={e=>{ if(e.key==='Enter'){ e.preventDefault(); addTyped(); } }}/>
                <input className="asg-input" placeholder="Latin name (optional)" value={typed.latin}
                  onChange={e=>setTyped({ ...typed, latin: e.target.value })} onKeyDown={e=>{ if(e.key==='Enter'){ e.preventDefault(); addTyped(); } }}/>
                <button type="button" className="fx-btn" onClick={addTyped}>Add</button>
                <button type="button" className="fx-btn" onClick={()=>setTyped(null)}>Cancel</button>
              </div>
            )}
            <div className="fx-latin">{otherSp.length ? 'All share the shelf’s watering and bands, set for the first species.' : 'For shelves that hold more than one species.'}</div>
          </div>
        </div>
        <div className="fx-2">
          <div className="fx-field" style={{marginBottom:18}}>
            <div className="fx-k">Propagation stage</div>
            <select className="fx-select" value={customStage ? '__custom' : stage} onChange={e=>onPickStage(e.target.value)}>
              <option value="">— none —</option>
              {STAGE_PRESETS.map(s=><option key={s} value={s}>{s}</option>)}
              <option value="__custom">Custom…</option>
            </select>
            {customStage && <input className="asg-input" style={{marginTop:8}} placeholder="Stage name (e.g. Air-layers)" value={stage} onChange={e=>setStage(e.target.value)}/>}
          </div>
          {(
            <div className="fx-field" style={{marginBottom:0}}>
              <div className="fx-k">Profile · saved for {sp.species}</div>
              <select className="fx-select" value={profId} onChange={e=>onPickProfile(+e.target.value)}>
                <option value={0}>Custom — settings below</option>
                {profList.map(p=><option key={p.id} value={p.id}>{(p.stage?p.stage+' · ':'')+p.name}</option>)}
              </select>
              <div className="fx-latin">{profErr || (profList.length ? 'Applying a profile fills the settings below.' : 'No saved profiles yet — dial in settings and save one.')}</div>
            </div>
          )}
        </div>
        {/* Saving as a profile lives right here, always visible. */}
        {(
          !showSave
            ? <div style={{display:'flex',alignItems:'center',gap:12,flexWrap:'wrap',marginTop:12}}>
                <button className="fx-btn" onClick={()=>{ setSaveMsg(''); setProfName(appliedProf?appliedProf.name:`${sp.species}${stage?' · '+stage:''}`); setShowSave(true); }}>Save these settings as a profile ›</button>
                {saveMsg && <span className="fx-latin">{saveMsg}</span>}
              </div>
            : <div className="asg-savebar">
                <span className="lbl">Save {stage?stage+' · ':''}as</span>
                <input className="asg-input" value={profName} onChange={e=>setProfName(e.target.value)} placeholder="Profile name"/>
                <button className="fx-btn primary" onClick={doSaveNew}>Save new</button>
                {appliedProf && <button className="fx-btn" onClick={doUpdate}>Update “{appliedProf.name}”</button>}
                <button className="fx-btn" onClick={()=>setShowSave(false)}>Cancel</button>
                {saveMsg && <span className="fx-warn" style={{width:'100%'}}>{saveMsg}</span>}
              </div>
        )}

        {/* ── WATERING ───────────────────────────────────────── */}
        <div className="asg-sec">Watering</div>
        <div className="asg-grid3">
          <div className="fx-field" style={{marginBottom:0}}>
            <div className="fx-k">Moisture band · %VWC</div>
            <RangeField lo={f.lo} hi={f.hi} setLo={set('lo')} setHi={set('hi')} min={1} max={100} unit="%VWC" ok={bandOk}/>
          </div>
          <div className="fx-field" style={{marginBottom:0}}>
            <div className="fx-k">Soak</div>
            <NumField v={f.durMin} set={set('durMin')} min={1} max={30} unit="min"/>
          </div>
          <div className="fx-field" style={{marginBottom:0}}>
            {/* Drain-back: the valve holds open, pump off. */}
            <div className="fx-k">Drain-back</div>
            <NumField v={f.drainMin} set={set('drainMin')} min={0} max={60} unit="min"/>
          </div>
        </div>
        <div className="asg-grid3" style={{marginTop:10}}>
          <div className="fx-field" style={{marginBottom:0}}>
            <div className="fx-k">Purge after drain</div>
            <NumField v={f.purgeAfterMin} set={set('purgeAfterMin')} min={0} max={1440} unit="min"/>
          </div>
          <div className="fx-field" style={{marginBottom:0}}>
            <div className="fx-k">Purge valve open</div>
            <NumField v={f.purgeSec} set={set('purgeSec')} min={0} max={600} unit="s"/>
          </div>
        </div>
        <div className="asg-hint" style={{marginTop:12}}>Pump rests above the high mark, triggers below the low. Drain-back holds the valve open after the pump stops so the tray drains back. The purge re-opens the valve once more, pump off, to clear water that trickles out of the pots after the drain; 0 s turns it off.</div>

        {/* ── MONITORING TARGETS ─────────────────────────────── */}
        <div className="asg-sec">Monitoring targets · happy band</div>
        <div className="fx-2">
          <div className="fx-field" style={{marginBottom:0}}>
            <div className="fx-k">Substrate EC</div>
            <RangeField lo={f.ecLo} hi={f.ecHi} setLo={set('ecLo')} setHi={set('ecHi')} min={0} max={3000} step={50} unit="µS/cm" ok={ecOk}/>
          </div>
          <div className="fx-field" style={{marginBottom:0}}>
            <div className="fx-k">Root zone temperature</div>
            <RangeField lo={f.tempLo} hi={f.tempHi} setLo={set('tempLo')} setHi={set('tempHi')} min={40} max={100} unit="°F" ok={tempOk}/>
          </div>
        </div>
        <div className="asg-hint" style={{marginTop:12}}>The unit monitors substrate EC &amp; root zone temperature but doesn’t control them — these bands drive the gauges and the time-in-target tracking.</div>

        {/* Lighting and fans are rack-wide and live on the Controls tab; a
            shelf never carries a copy of them. */}
        <div className="asg-hint" style={{marginTop:14}}>Lighting and circulation fans are rack-wide. Their schedules live on the Controls tab.</div>
    </Modal>
  );
}

/* ============ FLOW 3 · OFFLINE ============ */
// lastSync is the time of the last successful refresh ("—" if none has
// landed yet this session).
export function OfflineBanner({ lastSync='—' }){
  return (<div className="ban web"><span className="d"></span>{lastSync && lastSync!=='—'
    ? `Controller unreachable — showing last-known readings from ${lastSync} · retrying…`
    : 'Controller unreachable — no readings received yet · retrying…'}</div>);
}

// The emergency stop is active: every output is held off until a Grower or
// Steward resets the safety supervisor.
export function EstopBanner({ onReset, canReset }){
  return (
    <div className="ban web">
      <span className="d"></span>
      Emergency stop active — pump, valves and lighting held off until safety is reset
      {canReset &&
        <button className="fx-btn" style={{marginLeft:'auto',padding:'5px 12px'}} onClick={onReset}>Reset safety</button>}
    </div>
  );
}

/* ============ MAINTENANCE MODE ============ */
// System-wide banner: irrigation automation is suspended (lighting still runs;
// manual watering asks for confirmation). Stewards get a resume button
// (PUT /settings is admin-only).
export function MaintenanceBanner({ onExit, canConfigure }){
  return (
    <div className="ban web" style={{background:'var(--ochre-deep)'}}>
      <span className="d"></span>
      Maintenance mode · irrigation automation suspended — lighting still runs, manual watering asks first
      {canConfigure &&
        <button className="fx-btn" style={{marginLeft:'auto',padding:'5px 12px'}} onClick={onExit}>Resume automation</button>}
    </div>
  );
}

/* ============ ALERTS + NOTIFICATIONS ============ */
export function AlertBar({ alerts, onOpen }){
  if(!alerts || !alerts.length) return null;
  return (
    <div className="albar">
      {alerts.slice(0,3).map(a=>(
        <div className="alrow" key={a.id}>
          <span className="sev" style={{background:a.sev}}></span>
          <span className="kind">{a.kind}</span>
          <span className="msg">{a.msg}</span>
          <span className="prio">{a.prio}</span>
          <button className="ackb" onClick={onOpen}>Review</button>
        </div>
      ))}
      {alerts.length>3 && <button className="fx-btn" style={{alignSelf:'flex-start'}} onClick={onOpen}>+{alerts.length-3} more · Open alerts</button>}
    </div>
  );
}
function EscRow({ label, sub, on, tog, dim=false }){
  return (<div className="escrow" style={dim?{opacity:.45}:undefined}><div><div style={{fontFamily:'Newsreader',fontSize:'15px'}}>{label}</div>{sub && <div className="fx-k" style={{margin:'3px 0 0'}}>{sub}</div>}</div><div className={'toggle'+(on?' on':'')} onClick={dim?undefined:tog}><i></i></div></div>);
}
// Web Push switches for this device, from the live build's usePush hook,
// categories included.
function NotifyPanel({ push }){
  if(!push.signedIn) return <div className="fx-latin">Sign in to receive notifications on this device.</div>;
  if(!push.supported) return <div className="fx-latin">This browser cannot receive push notifications. On an iPhone, add the dashboard to the Home Screen first, then open it from there.</div>;
  const standalone = typeof window!=='undefined' && window.matchMedia && window.matchMedia('(display-mode: standalone)').matches;
  const iosHint = /iPhone|iPad/.test(navigator.userAgent) && !standalone;
  const sub = push.enabled ? 'On · arrives even with the dashboard closed'
    : push.permission==='denied' ? 'Blocked for this site in the browser settings'
    : iosHint ? 'On iPhone, add to Home Screen first'
    : push.busy ? 'Asking the browser…' : 'Off';
  return (
    <div className="esc-box">
      <EscRow label="Notifications on this device" sub={sub} on={push.enabled} tog={()=>{ if(push.busy) return; push.enabled ? push.disable() : push.enable(); }}/>
      {push.categories.map(c=> <EscRow key={c.k} label={c.label} sub={c.sub} dim={!push.enabled}
        on={!!(push.enabled && push.prefs && push.prefs[c.k])} tog={()=>push.setPref(c.k, !(push.prefs && push.prefs[c.k]))}/>)}
      <div className="escrow" style={{justifyContent:'flex-end',gap:'10px'}}>
        {push.error && <span className="fx-k" style={{color:'var(--oxblood)',marginRight:'auto',textTransform:'none',letterSpacing:0}}>{push.error}</span>}
        {push.tested && !push.error && <span className="fx-k" style={{marginRight:'auto'}}>Test sent · check the phone</span>}
        <button className="fx-btn" disabled={!push.enabled||push.busy} onClick={push.test}>Send test</button>
      </div>
    </div>
  );
}
export function AlertsModal({ alerts, push, onAck, onAckAll, onClose }){
  return (
    <Modal title="Alerts & Notifications" tag={alerts.length + ' active'} onClose={onClose} maxWidth="640px"
      footer={<React.Fragment><span className="note">Each signed-in device keeps its own switches.</span><button className="fx-btn" onClick={onClose}>Close</button><button className="fx-btn primary" onClick={onAckAll} disabled={!alerts.length}>Acknowledge all</button></React.Fragment>}>
      <div className="fx-k">Active alerts</div>
      {alerts.length
        ? <div className="albar" style={{marginBottom:'20px'}}>{alerts.map(a=>(
            <div className="alrow" key={a.id}><span className="sev" style={{background:a.sev}}></span><span className="kind">{a.kind}</span><span className="msg">{a.msg}</span><button className="ackb" onClick={()=>onAck(a.id)}>Acknowledge</button></div>))}</div>
        : <div className="fx-latin" style={{marginBottom:'20px'}}>No active alerts — all clear.</div>}
      <div className="fx-k">Phone notifications · this device</div>
      <NotifyPanel push={push}/>
    </Modal>
  );
}

/* ============ HISTORY + EXPORT ============ */
// The unit's real event log through `load(period)` (a PERIODS name, as the
// Environmental tab passes), newest first, with a CSV of what is shown.
export function HistoryModal({ onClose, load }){
  const [r,setR]=React.useState(DEFAULT_PERIOD);
  const [live,setLive]=React.useState({ rows:null, error:'' });
  React.useEffect(()=>{
    let alive=true;
    setLive({ rows:null, error:'' });
    load(r).then(rows=>{ if(alive) setLive({ rows:rows||[], error:'' }); })
      .catch(e=>{ if(alive) setLive({ rows:[], error:e.message||'could not read the event log' }); });
    return ()=>{ alive=false; };
  },[r,load]);
  const rows=live.rows||[];
  const q=v=>'"'+String(v==null?'':v).replace(/"/g,'""')+'"';
  const csv='timestamp,event,detail\n'+rows.map(x=>[q(x.ts),q(x.ev),q(x.em)].join(',')).join('\n');
  const href='data:text/csv;charset=utf-8,'+encodeURIComponent(csv);
  return (
    <Modal title="Event History" tag={live.rows===null ? 'Loading…' : rows.length+' entries'} onClose={onClose} maxWidth="720px"
      footer={<React.Fragment><span className="note">{rows.length>=500 ? 'Showing the newest 500 events in this period, from the unit’s own log.' : 'From the unit’s own event log, newest first.'}</span><button className="fx-btn" onClick={onClose}>Close</button></React.Fragment>}>
      <div className="hs-controls">
        <div className="seg">{PERIOD_NAMES.map(x=><button key={x} className={x===r?'on':''} onClick={()=>setR(x)}>{x}</button>)}</div>
        <a className="fx-btn" style={{marginLeft:'auto',textDecoration:'none'}} href={href} download={`propagation-unit-01-history-${r.replace(/\s/g,'').toLowerCase()}.csv`}>Export CSV</a>
      </div>
      <div className="hs-list">
        {live.error && <div className="hs-row"><span className="ev">Could not read the event log<em>{live.error}</em></span></div>}
        {live.rows && !live.error && rows.length===0 && <div className="hs-row"><span className="ev">No events in this period</span></div>}
        {rows.map((x,k)=>(
          <div className="hs-row" key={k}>
            <span className="ts" style={{color:'var(--char)'}}>{x.ts}</span>
            <span className="ev">{x.ev}<em>{x.em}</em></span>
            <span className="cat"><span className="sev" style={{background:x.sev}}></span></span>
          </div>
        ))}
      </div>
    </Modal>
  );
}
