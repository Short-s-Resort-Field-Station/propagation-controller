// The web dashboard (paper), served at "/": the shell (masthead, chips,
// banners, tabs and the modals the tabs open) and the Dashboard tab. Every
// other tab has its own file: shelves, batches, environmental, controls, and
// the add-ons' tabs (addontab.jsx).
import React from 'react';
import { RACK_STATUS, TANK_L, tankLiters, tankDays, latchWhy, lockoutWords } from './vocabulary.js';
import { ForestMark } from './gauges.jsx';
import { AssignModal, AlertsModal, HistoryModal, AlertBar, OfflineBanner, EstopBanner, MaintenanceBanner } from './flows.jsx';
import { Confirm } from './modal.jsx';
import { SignInModal } from './auth.jsx';
import { ControlsTab } from './controls.jsx';
import { ShelvesTab } from './shelves.jsx';
import { EnvironmentalTab } from './environmental.jsx';
import { BatchesTab } from './batches.jsx';
import { AddonTab } from './addontab.jsx';
import { RACK, isCycling } from '../common/status.js';
import { accessFor } from '../common/roles.js';

const DB_TABS = ['Dashboard','Shelf Management','Batches','Environmental','Controls'];
// Add-on tabs sit after Batches, where the Cameras tab sat before the
// cameras became an add-on.
const ADDON_TABS_AFTER = 'Batches';
const addonTabId = (name) => 'addon:' + name;
// Old links to a tab that is now an add-on's: "#cameras" opens the vision
// add-on's tab.
const ADDON_ALIASES = { cameras: 'vision' };
// The dashboard's own look, for the add-on tabs: the console is dark.
const DASHBOARD_THEME = 'dark';

// ---------- DASHBOARD (overview + log) ----------
// What the Rack Status cell says under each rack status.
const STATUS_NOTE = {
  [RACK.OPERATIONAL]: ()=>'All subsystems nominal',
  [RACK.WATERING]: ()=>'Cycle in progress',
  [RACK.DRAINING]: ()=>'Tray draining back',
  [RACK.MAINTENANCE]: ()=>'Automation suspended',
  // A lockout names itself.
  [RACK.LOCKED_OUT]: (lockouts)=>'Pump locked out · '+(lockouts.length ? lockoutWords(lockouts) : 'see safety'),
  [RACK.FAULT]: ()=>'Check diagnostics',
};

function OverviewTab({ shelves, reservoir, reservoirOnline=true, reservoirCutoff, rackStatus, lockouts=[], log, alerts, onOpenAlerts, onOpenHistory }){
  const active = shelves.filter(s=>s.active);
  const rs = RACK_STATUS[rackStatus] || RACK_STATUS[RACK.OPERATIONAL];
  const vacant = shelves.length - active.length;
  const watering = shelves.filter(s=>isCycling(s.status)).length;
  const statusNote = (STATUS_NOTE[rackStatus] || STATUS_NOTE[RACK.FAULT])(lockouts);
  const cells = [
    { k:'Rack Status', v:rackStatus, dot:rs.col, n: statusNote },
    // A stale level probe shows "—" and says so; days are an estimate.
    reservoirOnline
      ? { k:'Reservoir', v:reservoir, unit:'%', n:`est. ${tankDays(reservoir)} days remaining` }
      : { k:'Reservoir', v:'—', unit:'%', n:'level sensor offline' },
    { k:'Active Shelves', v:active.length, unit:' / '+shelves.length, n: vacant? vacant+(vacant===1?' bay':' bays')+' unassigned':'All bays assigned' },
    { k:'Watering Now', v:watering, n: watering? 'Cycle in progress':'Pump at rest' },
    // The same count as the Alerts button: shelf problems, the reservoir and
    // forced relays alike.
    { k:'Active Alerts', v:alerts.length, n: alerts.length ? alerts[0].kind + (alerts[0].shelf && alerts[0].shelf !== '—' ? ' · Shelf '+alerts[0].shelf : '') : 'None outstanding' },
  ];
  return (
    <div>
      <div className="db-h">
        <div className="ttl">Operations Overview</div>
        <div className="sub">Department of Forestry · Native Nursery Programme</div>
      </div>
      {alerts.length>0 && <AlertBar alerts={alerts} onOpen={onOpenAlerts}/>}
      <div className="stat-grid">
        {cells.map((c,i)=>(
          <div className="stat-cell" key={i}>
            <div className="k">{c.k}</div>
            <div className="v" style={{color: i===0?rs.ink:'var(--ink)'}}>
              {c.v}{c.unit && <small>{c.unit}</small>}
            </div>
            {c.dot
              ? <div className="mini"><span className="d" style={{background:c.dot}}></span>{c.n}</div>
              : <div className="n">{c.n}</div>}
          </div>
        ))}
      </div>

      <div className="db-2col">
        <div className="panel">
          <div className="ph"><div className="pt">Event Log</div><button className="pm" onClick={onOpenHistory} style={{border:'1px solid var(--ink)',borderRadius:'4px',padding:'5px 11px',background:'var(--paper)',cursor:'pointer'}}>Full history &rsaquo;</button></div>
          <div className="pb">
            <div className="log">
              {log.map((e,i)=>(
                <div className="log-row" key={i}>
                  <span className="ts">{e.ts}</span>
                  <div className="ev"><span className="sev" style={{background:e.sev}}></span><div>{e.ev}<em>{e.em}</em></div></div>
                </div>
              ))}
            </div>
          </div>
        </div>
        <div className="panel" style={{alignSelf:'start'}}>
          <div className="ph"><div className="pt">Reservoir</div><div className="pm">{TANK_L} L Tank · {Math.round(TANK_L/3.785)} gal</div></div>
          <div className="pb">
            <div className="db-glass">
              <div className="tube">
                <i style={{height:(reservoirOnline?reservoir:0)+'%'}}></i>
                <div className="tk"></div>
                <div className="floor"></div>
              </div>
              <div className="rd">
                <div className="pc">{reservoirOnline?reservoir:'—'}<span>%</span></div>
                <div className="est">
                  {reservoirOnline
                    ? <React.Fragment>est. {tankLiters(reservoir)} L on hand<br/>est. {tankDays(reservoir)} days remaining<br/>Estimates · uncalibrated flow</React.Fragment>
                    : <React.Fragment>level sensor offline<br/>no fresh reading<br/>check the reservoir probe</React.Fragment>}
                </div>
              </div>
            </div>
            <div className="db-glass-st">
              <span className="db-chip" style={{color:!reservoirOnline?'var(--oxblood)':reservoir>reservoirCutoff?'var(--sage)':'var(--oxblood)'}}>
                <i className="dia"></i>{!reservoirOnline?'Sensor offline':reservoir>reservoirCutoff?'Level nominal':'Refill required'}
              </span>
              <span className="k">lockout floor · {reservoirCutoff}%</span>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

// AssignModal initial values from a live shelf (quick edit): its stored
// settings (Shelf.raw, already in the modal's field names) plus the band
// and the first species. Every stored value is carried, so a save never
// resets one the modal does not show.
function editInitial(s){
  const raw = s.raw || {};
  return {
    ...raw,
    species: (raw.speciesList && raw.speciesList[0] && raw.speciesList[0].name) || s.species,
    speciesList: raw.speciesList || [],
    lo: s.lo, hi: s.hi,
  };
}

// Deep-linkable tabs: "/#environmental", "/#controls", "/#shelves", and an
// add-on's tab by its name ("/#vision"). A hash that names no built-in tab
// is taken as an add-on's; until the add-on list says otherwise the
// Dashboard tab shows.
const BUILTIN_HASHES = { dashboard:'Dashboard', shelves:'Shelf Management', shelf:'Shelf Management',
  environmental:'Environmental', controls:'Controls', batches:'Batches' };
export function tabForHash(hash){
  const h = String(hash || '').replace('#','').toLowerCase();
  if (BUILTIN_HASHES[h]) return BUILTIN_HASHES[h];
  if (!h) return 'Dashboard';
  return addonTabId(ADDON_ALIASES[h] || h);
}
function initialTab(){
  return tabForHash(typeof location !== 'undefined' ? location.hash : '');
}

// `unit` and `actions` are useUnitState's state and actions, from the live
// build (main-dashboard.jsx) or the preview's stand-ins (preview.jsx); the
// tabs read what they need from them. Shelf actions take the shelf's zone
// key and resolve true or false without rejecting; the `stores`
// (live/bridges.js: batches, cameras, profiles, loadBox) reject and each tab
// shows the message. `session` null is the public, read-only view. `auth`
// ({ accounts, canConfigure, openOperators }) enables sign-in and operator
// management; without it there is no sign-in. `addons` is the add-on list
// (GET /addons: name, title, tab, up) and `addonHost` ({ base, moduleUrl,
// importer? }) what their tabs need; without them there are no add-on tabs.
export function Dashboard({ unit, actions, alerts, onAck, onAckAll, session=null, onSignIn, onSignOut, signInRequest=0, auth=null,
  push, getSeries, loadHistory, stores, addons=[], addonHost=null }){
  const { shelves, species, reservoir, reservoirOnline, reservoirCutoff, rackStatus, lockouts, latched, estop,
    rack, log, connection, lastSync, toast, maintenance } = unit;
  const [chosenTab, setTab] = React.useState(initialTab);
  const tabAddons = addonHost ? addons.filter((a)=>a && a.tab) : [];
  const tabs = DB_TABS.flatMap((t)=> t===ADDON_TABS_AFTER
    ? [{ id:t, label:t }, ...tabAddons.map((a)=>({ id:addonTabId(a.name), label:a.title || a.name, addon:a }))]
    : [{ id:t, label:t }]);
  const current = tabs.find((t)=>t.id===chosenTab) || tabs[0];
  const tab = current.id;
  const [assignFor, setAssignFor] = React.useState(null); // { n, zoneKey, initial? }
  const [showSignIn, setShowSignIn] = React.useState(false);
  const [showEstop, setShowEstop] = React.useState(false); // confirm e-stop / reset
  // The live build bumps signInRequest on any 401: reopen sign-in.
  React.useEffect(()=>{ if(signInRequest) setShowSignIn(true); }, [signInRequest]);
  const [showSignOut, setShowSignOut] = React.useState(false);
  const [showAlerts, setShowAlerts] = React.useState(false);
  const [showHistory, setShowHistory] = React.useState(false);
  const [showMaint, setShowMaint] = React.useState(false);
  // Disable and Clear Bay confirm like every other state-changing control.
  const [confirmShelf, setConfirmShelf] = React.useState(null); // { n, zoneKey, kind:'disable'|'clear' }
  const chip = (fn)=>({ role:'button', tabIndex:0, onClick:fn, onKeyDown:(e)=>{ if(e.key==='Enter'||e.key===' '){ e.preventDefault(); fn(); } } });
  const rs = RACK_STATUS[rackStatus] || RACK_STATUS[RACK.OPERATIONAL];

  const access = accessFor(session);
  // What an add-on tab is handed (docs/ADDONS.md §5).
  const navigate = React.useCallback((hash)=>{
    const h = String(hash || '');
    try { history.replaceState(null, '', h.startsWith('#') ? h : '#'+h); } catch { /* no history (tests) */ }
    setTab(tabForHash(h));
  }, []);
  const addonCtx = React.useMemo(()=>({
    base: addonHost ? addonHost.base : '',
    session: session ? { username: session.name, role: session.code } : null,
    theme: DASHBOARD_THEME,
    navigate,
    toast: (message, kind)=>{ if (actions.toast) actions.toast(message, kind); },
  }), [addonHost, session, navigate, actions]);
  const canToggleMaint = access.canConfigure; // PUT /settings is admin-only
  const canStop = access.canOperate;
  // A latched lockout (the pump ran past its limit) needs the same reset as
  // an e-stop.
  const needsReset = estop || latched.length>0;
  const latchedText = lockoutWords(latched);
  const shelfRef = (s)=>({ n:s.n, zoneKey:s.zoneKey });
  return (
    <div className="db">
      {connection==='offline' && <OfflineBanner lastSync={lastSync}/>}
      {/* The e-stop banner outranks maintenance. */}
      {estop && <EstopBanner canReset={canStop} onReset={()=>setShowEstop(true)}/>}
      {/* The maintenance banner sits under any offline banner. */}
      {maintenance && <MaintenanceBanner canConfigure={canToggleMaint} onExit={()=>setShowMaint(true)}/>}
      <div className="db-top">
       <div className="db-mast">
        <div className="db-brand" aria-hidden="true"></div>
        <div className="db-mh">
          <div className="db-seal"><ForestMark size={120}/></div>
          <div className="eye"><span className="dia"></span>Short’s Field Station · Department of Forestry<span className="dia"></span></div>
          <div className="ttl">Propagation Unit · No. 01</div>
        </div>
        <div className="db-chips">
        <div className={'db-alertbtn'+(alerts.length?'':' calm')} {...chip(()=>setShowAlerts(true))}>
          Alerts <span className="cnt">{alerts.length}</span>
        </div>
        {auth && auth.canConfigure &&
          <div className="db-user" {...chip(auth.openOperators)} title="Manage operators">Operators</div>}
        {session
          ? <div className="db-user" {...chip(()=>setShowSignOut(true))} title="Sign out">
              <span style={{width:9,height:9,borderRadius:'50%',background:'var(--sage)'}}></span>
              <div className="who"><b>{session.name}</b><span className="role">{session.role}</span></div>
            </div>
          : <div className="db-user" {...chip(()=>setShowSignIn(true))}>Sign In</div>}
        {/* Maintenance toggle, Steward only (PUT /settings is admin-only). Confirms both ways. */}
        {canToggleMaint &&
          <div className="db-user" {...chip(()=>setShowMaint(true))}
            title={maintenance?'Resume irrigation automation':'Suspend irrigation automation'}
            style={maintenance?{borderColor:'var(--ochre-deep)',color:'var(--ochre-deep)'}:undefined}>
            <span style={{width:9,height:9,borderRadius:'50%',background:maintenance?'var(--ochre-deep)':'var(--char)'}}></span>
            {maintenance?'Maintenance On':'Maintenance'}
          </div>}
        {/* Emergency stop and reset safety, Grower and up. Confirms both ways. */}
        {canStop &&
          <div className={'db-user db-estop'+(needsReset?' active':'')} {...chip(()=>setShowEstop(true))}
            title={needsReset?'Reset the safety supervisor':'Emergency stop — all outputs off'}>
            {needsReset?'Reset safety':'E-STOP'}
          </div>}
        </div>
       </div>
       <div className="db-tabbar">
        <div className="db-tabs">
          {tabs.map(t=>(
            <button key={t.id} className={'db-tab'+(t.id===tab?' on':'')} onClick={()=>setTab(t.id)}>{t.label}</button>
          ))}
        </div>
        <div className="db-statuschip">
          <span className="d" style={{background:rs.col}}></span>{rackStatus}
        </div>
       </div>
      </div>
      {/* The last rejected command, under the top bar. */}
      {toast && <div className="db-toast" onClick={actions.dismissToast} role="status"><span className="d"></span>{toast.text}</div>}
      <div className="db-body">
        {tab==='Dashboard' && <OverviewTab shelves={shelves} reservoir={reservoir} reservoirOnline={reservoirOnline} reservoirCutoff={reservoirCutoff} rackStatus={rackStatus} lockouts={lockouts} log={log} alerts={alerts} onOpenAlerts={()=>setShowAlerts(true)} onOpenHistory={()=>setShowHistory(true)}/>}
        {tab==='Shelf Management' && <ShelvesTab shelves={shelves} rack={rack} access={access}
          onOpenAssign={(s)=>setAssignFor(shelfRef(s))}
          onOpenEdit={(s)=>setAssignFor({ ...shelfRef(s), initial:editInitial(s) })}
          onEnable={(s)=>actions.setShelfEnabled(s.zoneKey, true)}
          onAskDisable={(s)=>setConfirmShelf({ ...shelfRef(s), kind:'disable' })}
          onAskClear={(s)=>setConfirmShelf({ ...shelfRef(s), kind:'clear' })}/>}
        {tab==='Environmental' && <EnvironmentalTab getSeries={getSeries} shelves={shelves}/>}
        {tab==='Batches' && <BatchesTab store={stores.batches} access={access} catalog={species}/>}
        {current.addon && <AddonTab key={current.addon.name} addon={current.addon} url={addonHost.moduleUrl(current.addon.tab)}
          importer={addonHost.importer} ctx={addonCtx}/>}
        {tab==='Controls' && <ControlsTab access={access} unit={unit} actions={actions} loadBox={stores.loadBox}/>}
      </div>

      {assignFor && <AssignModal shelfN={assignFor.n} catalog={species} initial={assignFor.initial} onClose={()=>setAssignFor(null)}
        onAssign={(f)=>{ actions.assign(assignFor.zoneKey, f); setAssignFor(null); }}
        onClear={()=>{ actions.unassign(assignFor.zoneKey); setAssignFor(null); }}
        onDisable={()=>{ actions.setShelfEnabled(assignFor.zoneKey, false); setAssignFor(null); }}
        profiles={stores.profiles}/>}
      {/* Confirm the e-stop or the reset. */}
      {showEstop && <Confirm
        title={needsReset?'Reset safety':'Emergency stop'}
        body={estop
          ? 'Clear the emergency stop? Automation resumes.'+(latched.length?' The latched lockout ('+latchedText+') is cleared too.':'')+' A lockout that tracks a live condition, like a low reservoir, stays until the condition clears.'
          : latched.length
            ? 'Clear the latched lockout ('+latchedText+')? '+latchWhy(latched)+' Look at the pump, the tray and the reservoir before you reset.'
            : 'Stop everything now? Pump, valves and lighting are switched off and held off until a Grower or Steward resets safety.'}
        confirmLabel={needsReset?'Reset':'E-STOP'} danger={!needsReset}
        onCancel={()=>setShowEstop(false)}
        onConfirm={()=>{ (needsReset ? actions.safetyReset : actions.emergencyStop)(); setShowEstop(false); }}/>}
      {/* Confirm disabling or clearing a shelf. */}
      {confirmShelf && <Confirm
        title={confirmShelf.kind==='clear' ? `Clear Shelf ${confirmShelf.n}` : `Disable Shelf ${confirmShelf.n}`}
        body={confirmShelf.kind==='clear'
          ? 'Remove the specimen and its settings from this bay? The shelf becomes vacant and nothing waters it until a new assignment is made.'
          : 'Pause this shelf? Its probe readings are ignored and no soak will fire for it until it is enabled again.'}
        confirmLabel={confirmShelf.kind==='clear' ? 'Clear bay' : 'Disable shelf'} danger={confirmShelf.kind==='clear'}
        onCancel={()=>setConfirmShelf(null)}
        onConfirm={()=>{ const c=confirmShelf; setConfirmShelf(null); if(c.kind==='clear') actions.unassign(c.zoneKey); else actions.setShelfEnabled(c.zoneKey,false); }}/>}
      {/* Confirm entering or leaving maintenance mode. */}
      {showMaint && <Confirm
        title={maintenance?'Resume automation':'Enter maintenance mode'}
        body={maintenance
          ? 'Resume irrigation automation? Moisture triggers and schedules will run again on all enabled shelves.'
          : 'Suspend irrigation automation across the rack? Pumps won’t fire from moisture triggers or schedules while you work. Lighting keeps running and you can still water a shelf by hand.'}
        confirmLabel={maintenance?'Resume':'Enter maintenance'}
        onCancel={()=>setShowMaint(false)}
        onConfirm={()=>{ actions.setMaintenance(!maintenance); setShowMaint(false); }}/>}
      {showSignIn && auth && <SignInModal accounts={auth.accounts} onClose={()=>setShowSignIn(false)} onSignIn={(op)=>{ onSignIn(op); setShowSignIn(false); }}/>}
      {showSignOut && <Confirm title="Sign out" body={`Sign out ${session?session.name:''}? Unsaved control changes are discarded.`} confirmLabel="Sign out" danger onCancel={()=>setShowSignOut(false)} onConfirm={()=>{ onSignOut(); setShowSignOut(false); }}/>}
      {showAlerts && <AlertsModal alerts={alerts} push={push} onAck={onAck} onAckAll={onAckAll} onClose={()=>setShowAlerts(false)}/>}
      {showHistory && <HistoryModal load={loadHistory} onClose={()=>setShowHistory(false)}/>}
    </div>
  );
}
