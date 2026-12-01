// The rack's touch face, served at /ui/touch: three shelf plates over the
// reservoir, framed as a flat, bilaterally symmetric apparatus face with
// engraved labels and diamond ornaments. Tap a plate for its detail screen
// (water, drain, lights, fans). The default face; list-face.jsx is the
// parked alternative.
import React from 'react';
import { STATUS, RACK_STATUS, lcdColor, TANK_L, tankLiters, tankDays, lockoutWords, latchWhy } from '../vocabulary.js';
import { Dial, Drop } from '../gauges.jsx';
import {
  cycleText, fmtSecs, usePressHold, usePowerDown, useOneAtATime, RackPopup, PowerDownPopup,
  RackFrame, ThemeIcon, ModeSwitch, relayMode,
} from './rack-common.jsx';
import { SHELF, RACK, isCycling } from '../../common/status.js';
import { fmtClock } from '../../common/time.js';

const tempText = (s) => (s.temp > 0 ? `${s.temp}°F` : '—');
const DETAIL_DIAL = 96; // shelf-detail dial, px

// The largest square the element's box allows, tracked as it resizes, so a
// plate's dial fills its box.
function useBoxSize(ref){
  const [size, setSize] = React.useState(0);
  React.useLayoutEffect(()=>{
    const el = ref.current; if(!el) return;
    const measure = ()=>{ const r = el.getBoundingClientRect(); setSize(Math.max(0, Math.floor(Math.min(r.width, r.height)))); };
    measure();
    if(typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(measure); ro.observe(el);
    return ()=>ro.disconnect();
  }, [ref]);
  return size;
}

// A plate: common names, Latin beneath, the dial sized to its box, the
// reading, temperature and EC, and a status tag with the drop glyph for the
// water states.
const WATER_STATES = { [SHELF.WATERING]:1, [SHELF.DRAINING]:1, [SHELF.QUEUED]:1 };
function Plate({ s, onOpen }){
  const col = lcdColor(s.status);
  const box = React.useRef(null);
  const size = useBoxSize(box) || 120;
  const vacant = !s.active && !s.assigned;
  const status = vacant ? SHELF.VACANT : (s.queued ? SHELF.QUEUED : s.status);
  // One species per line (two names always fit; a 38-character pair never did).
  const lines = (txt, sep) => String(txt || '').split(sep).map(t => t.trim()).filter(Boolean);
  const common = vacant ? ['Vacant Bay'] : lines(s.species, ' + ');
  const latin = vacant ? ['No specimen'] : lines(s.latin, ' · ');
  return (
    <div className={'plates-plate'+(vacant?' vacant':'')} onClick={()=>!vacant && onOpen(s)}>
      <div className="ph">Shelf · {s.n}</div>
      <div className="cn" style={vacant?{color:'var(--sfaint)'}:undefined}>{common.map((t,i)=><span key={i}>{t}</span>)}</div>
      <div className="lt">{latin.length ? latin.map((t,i)=><span key={i}>{t}</span>) : <span>&nbsp;</span>}</div>
      <div className="dial" ref={box}>
        <Dial value={s.moisture} lo={s.lo} hi={s.hi} active={!!s.probe && !vacant} hasBand={s.hasRule!==false} size={size}/>
      </div>
      {s.probe && !vacant
        ? <div className="rd">{s.moisture} <small>%VWC</small></div>
        : <div className="rd noprobe" style={vacant?{color:'var(--sfaint)'}:undefined}>{vacant ? 'standby' : 'no probe'}</div>}
      <div className="tp">{vacant ? ' ' : `${tempText(s)} · EC ${s.ec!=null ? s.ec : '—'}`}</div>
      <div className="tag" style={{color: vacant ? 'var(--sfaint)' : col}}>
        {WATER_STATES[status] ? <Drop hollow={status===SHELF.QUEUED}/> : <span className="d"></span>}{status}
      </div>
    </div>
  );
}

// "Forced on until 14:05 · relay is off": a manual override and, when the
// relay disagrees, what the relay is doing.
const forcedText = (o, relayOn)=>`Forced ${o.mode}${o.until ? ' until '+fmtClock(o.until) : ''}`
  + (relayOn !== (o.mode==='on') ? ` · relay is ${relayOn?'on':'off'}` : '');

// One shelf's detail screen: three dials, the rack-wide lights and fans
// (`rack`, adapter.buildRackLighting), and the water row (water, drain
// chooser, stop, cancel).
export function PlateDetail({ s, onBack, onWater, onDrain, onPurge, onCancel, onStop, watering, busy=false, pending=false, theme, onLight, onFan, rack, maintenance, onSetMaintenance, onSetEnabled, connection='online', lastSync='—' }){
  const col = watering ? 'var(--river-l)' : lcdColor(s.status);
  const label = watering ? SHELF.WATERING : s.status;
  const sev = watering ? STATUS[SHELF.WATERING].sev : (STATUS[s.status] || STATUS[SHELF.INACTIVE]).sev;
  // A disabled shelf cannot be watered (the engine rejects it); a manual
  // water while maintenance is on asks first.
  const disabled = !s.active;
  // Offline: every control is inert and says so.
  const offline = connection==='offline';
  const [confirmWater, setConfirmWater] = React.useState(false);
  // One Drain button; a tap swaps the row for Purge (the shelf's
  // purge_seconds) / Drain (full drain-back) / Cancel.
  const [chooseDrain, setChooseDrain] = React.useState(false);
  // Disable Shelf and Maintenance live behind a press-and-hold on the
  // soil-moisture dial (3 s), like the power-down: the 480-px panel has no
  // room for two more permanent plaques.
  const [service, setService] = React.useState(false);
  const serviceHold = usePressHold(3000, ()=>setService(true));
  React.useEffect(()=>{ if(busy||offline||disabled||pending) setChooseDrain(false); }, [busy, offline, disabled, pending]);
  const purgeSec = s.raw && s.raw.purgeSec ? s.raw.purgeSec : 0;
  const drainMin = s.raw && s.raw.drainMin ? s.raw.drainMin : 0;
  const tapWater = ()=>{ if(offline||pending) return; if(maintenance){ setConfirmWater(true); } else { onWater(); } };
  const guard = (fn)=>(...a)=>{ if(offline) return; fn(...a); };
  const tN = (s.temp-60)/30*100;
  const { lightOn, lightOverride, lightSchedule: sched, fanOn, fanOverride } = rack;
  return (
    <div className={"plates-detail"+(theme==='light'?' light':'')}>
      <RackFrame/>
      <div className="plates-dinner">
        <div className="plates-dtop">
          <button className="plates-plaque" onClick={onBack}>‹ Return</button>
          {/* An armed post-drain purge sits in the spare middle of the top row
              (the 480-px panel has no line to give) so nobody purges by hand
              what the engine is about to do anyway. */}
          {!offline && !busy && !disabled && s.purgeDue ? (
            <span className="plates-purgedue">Auto purge · {fmtSecs(s.purgeDue.seconds)} at {fmtClock(s.purgeDue.at)}</span>
          ) : null}
          <span className="plates-plaque" style={{color:col,borderColor:col}}><span style={{width:6,height:6,background:col,transform:'rotate(45deg)',display:'inline-block'}}></span>{label} · {sev}</span>
        </div>
        <div className="plates-dname">
          <div className="nm">{s.species}{s.latin ? <em className="lat"> {s.latin}</em> : null}</div>
          <div className="tg">Shelf {s.n}{s.latin ? <React.Fragment> · <em>{s.latin}</em></React.Fragment> : null}</div>
        </div>
        {/* The same dial as the home plates for all three readings, the
            reading beside it. Temperature spans 60–90 °F and EC 0–3000 µS/cm
            along the sweep. No probe: no needle, a dimmed dash. */}
        <div className="plates-dial3">
          <div className="plates-dcell plates-hold" {...serviceHold}>
            <div className="k">Soil Moisture</div>
            <div className="plates-dwrap">
              <Dial value={s.moisture} lo={s.lo} hi={s.hi} active={!!s.probe} hasBand={s.hasRule!==false} size={DETAIL_DIAL}/>
              <div className="plates-readout">{s.probe ? <React.Fragment><b>{s.moisture}</b><small>%VWC</small></React.Fragment> : <b className="np">—</b>}</div>
            </div>
            <div className="plates-dtgt">{s.hasRule===false ? <span className="np">Target · not set</span> : <React.Fragment>Target · <b>{s.lo}–{s.hi}%</b></React.Fragment>}</div>
          </div>
          <div className="plates-dcell">
            <div className="k">Root Zone Temp</div>
            <div className="plates-dwrap">
              <Dial value={tN} lo={s.tempBand?(s.tempBand[0]-60)/30*100:0} hi={s.tempBand?(s.tempBand[1]-60)/30*100:0} active={s.temp>0} hasBand={!!s.tempBand} size={DETAIL_DIAL} unit="°F" nums={['60','75','90']} label={`${s.temp} °F`}/>
              <div className="plates-readout">{s.temp>0 ? <React.Fragment><b>{s.temp}</b><small>°F</small></React.Fragment> : <b className="np">—</b>}</div>
            </div>
            <div className="plates-dtgt">{s.tempBand ? <React.Fragment>Band · <b>{s.tempBand[0]}–{s.tempBand[1]}°F</b></React.Fragment> : <span className="np">Band · not set</span>}</div>
          </div>
          <div className="plates-dcell">
            <div className="k">Substrate EC</div>
            <div className="plates-dwrap">
              {/* The dial spans 0–3000 µS/cm, the working range for
                  propagation substrate; the probe itself reads to 20,000. */}
              <Dial value={s.ec!=null ? Math.min(100,(s.ec/3000)*100) : 0} lo={s.ecBand?(s.ecBand[0]/3000)*100:0} hi={s.ecBand?(s.ecBand[1]/3000)*100:0} active={s.ec!=null} hasBand={!!s.ecBand} size={DETAIL_DIAL} unit="µS" nums={['0','1.5k','3k']} label={`${s.ec} µS/cm`}/>
              <div className="plates-readout">{s.ec!=null ? <React.Fragment><b>{s.ec}</b><small>µS/cm</small></React.Fragment> : <b className="np">—</b>}</div>
            </div>
            {/* Keep µS/cm out of the caption's text-transform:uppercase: µ
                uppercases to Μ (mu) and the unit misreads as mS/cm. */}
            <div className="plates-dtgt">{s.ecBand ? <React.Fragment>Band · <b>{s.ecBand[0]}–{s.ecBand[1]} <span style={{textTransform:'none'}}>µS/cm</span></b></React.Fragment> : <span className="np">Band · not set</span>}</div>
          </div>
        </div>
        <div className="plates-controls2">
          {/* The lit button is the mode; the line beside it says what the
              relay is doing now. A manual override shows wherever the
              lights are switched. */}
          <div className="plates-light">
            <div className="ll"><span className="k">Lighting · Rack</span><span className="ph">{lightOverride ? forcedText(lightOverride, lightOn) : `${sched.on} – ${sched.off} · ${lightOn?'on':'off'} now`}</span></div>
            <ModeSwitch className="plates-seg three" mode={relayMode(lightOverride)} disabled={offline} onSet={onLight}/>
          </div>
          <div className="plates-light">
            <div className="ll"><span className="k">Fans · Rack</span><span className="ph">{fanOverride ? forcedText(fanOverride, fanOn) : `Circulation · ${fanOn?'on':'off'} now`}</span></div>
            <ModeSwitch className="plates-seg three" mode={relayMode(fanOverride)} disabled={offline} onSet={onFan}/>
          </div>
        </div>
        <div className="plates-water">
          {offline ? (
            <div className="plates-plaque plates-offline" style={{justifyContent:'center',width:'100%'}}>Controller offline — last reading {lastSync}</div>
          ) : busy ? (
            // The zone is watering or draining: the engine's real phase, and
            // Stop is the only irrigation control offered.
            <div className="plates-wrow busy">
              <div className="plates-pump"><div className="tk"></div><span className="lbl">{cycleText(s.cycle, s.status===SHELF.DRAINING ? 'Draining' : 'Cycle running')}</span></div>
              <button className="plates-wbtn plates-dbtn plates-stop" disabled={pending} onClick={onStop} title="Stop this cycle: pump off, valve closed">Stop</button>
            </div>
          ) : s.queued ? (
            // Waiting behind another cycle: say so, and let it be taken back
            // out of the queue.
            <div className="plates-wrow busy">
              <div className="plates-pump"><div className="tk"></div><span className="lbl">{`${s.queued.kind} queued${s.queued.behind ? ` · after Shelf ${s.queued.behind}` : ''}`}</span></div>
              <button className="plates-wbtn plates-dbtn plates-stop" disabled={pending} onClick={onCancel} title="Remove this shelf from the irrigation queue">Cancel</button>
            </div>
          ) : watering ? (
            <div className="plates-pump"><div className="tk"></div><span className="lbl">{cycleText(s.cycle, 'Cycle accepted · starting')}</span></div>
          ) : disabled ? (
            <div className="plates-plaque" style={{justifyContent:'center',width:'100%',color:'var(--sfaint)'}}>Shelf disabled — hold the moisture dial to enable</div>
          ) : chooseDrain ? (
            <div className="plates-wrow choose">
              <button className="plates-wbtn plates-dbtn" disabled={pending || !purgeSec} onClick={()=>{ setChooseDrain(false); onPurge(); }}
                title="Open valve briefly, pump off, to clear trickle-down">Purge{purgeSec ? <small> · {fmtSecs(purgeSec)}</small> : <small> · off</small>}</button>
              <button className="plates-wbtn plates-dbtn" disabled={pending} onClick={()=>{ setChooseDrain(false); onDrain(); }}
                title="Open valve for the full drain-back time, pump off">Drain{drainMin ? <small> · {drainMin} min</small> : null}</button>
              <button className="plates-wbtn plates-dbtn plates-cancel" onClick={()=>setChooseDrain(false)}>Cancel</button>
            </div>
          ) : (
            <div className="plates-wrow">
              <button className="plates-wbtn" disabled={pending} onClick={tapWater}><span className="d"></span>{pending ? 'Sending…' : 'Water Now'}<span className="d"></span></button>
              {/* Drain: valve open for the drain-back time, pump locked off,
                  for a tray left full by an interrupted cycle. A tap opens
                  the Purge / Drain chooser. */}
              <button className="plates-wbtn plates-dbtn" disabled={pending} onClick={()=>{ if(!pending) setChooseDrain(true); }} title="Purge or drain this tray (pump stays off)">Drain</button>
            </div>
          )}

        </div>
      </div>
      {service && (
        <RackPopup back="confirm" tone="var(--ochre-l)" maxWidth={460} padding="22px 24px" onClose={()=>setService(false)}
          title={`Shelf ${s.n} · Service`}
          actions={
            <div style={{display:'flex',gap:10,justifyContent:'center',flexWrap:'wrap'}}>
              <button className="plates-plaque" style={{justifyContent:'center'}} onClick={()=>setService(false)}>Cancel</button>
              <button className="plates-plaque" style={{justifyContent:'center'}} disabled={offline}
                onClick={guard(()=>{ setService(false); onSetEnabled(s.zoneKey, disabled); })}>
                {disabled ? 'Enable Shelf' : 'Disable Shelf'}
              </button>
              <button className="plates-plaque" style={{justifyContent:'center',...(maintenance?{color:'var(--ochre-l)',borderColor:'var(--ochre-l)'}:{})}} disabled={offline}
                onClick={guard(()=>{ setService(false); onSetMaintenance(!maintenance); })}>
                {maintenance ? 'Exit Maintenance' : 'Maintenance'}
              </button>
            </div>
          }>
          {disabled ? 'This shelf is out of automation.' : 'Take this shelf out of automation,'}{' '}
          {maintenance ? 'The rack is in maintenance mode.' : 'or put the whole rack into maintenance.'}
        </RackPopup>
      )}
      {/* Confirm a hand-water while maintenance mode is on. */}
      {confirmWater && (
        <RackPopup back="confirm" tone="var(--ochre-l)" maxWidth={420} padding="22px 24px" onClose={()=>setConfirmWater(false)}
          title="Maintenance mode is on"
          actions={
            <div style={{display:'flex',gap:10,justifyContent:'center'}}>
              <button className="plates-plaque" style={{justifyContent:'center'}} onClick={()=>setConfirmWater(false)}>Cancel</button>
              <button className="plates-wbtn" style={{padding:'10px 20px'}} onClick={()=>{ setConfirmWater(false); onWater(); }}>Water Now</button>
            </div>
          }>
          Water Shelf {s.n} by hand anyway? Automation stays suspended.
        </RackPopup>
      )}
    </div>
  );
}

// Shelf actions take the shelf's zone key; onLight and onFan take
// 'on' | 'off' | 'auto'. `rack` is the rack-wide lights and fans.
export function PlatesFace({ shelves, reservoir, reservoirOnline=true, rackStatus, lockouts=[], clock, day, onWater, onDrain, onPurge, onStop, onShutdown, onLight, onFan, rack, estop=false, latched=[], onSafetyReset, reservoirCutoff, theme, connection='online', initialOpen, onThemeToggle, maintenance=false, onSetMaintenance, onSetEnabled, toast=null, onDismissToast, lastSync='—' }){
  const [open, setOpen] = React.useState(initialOpen ? { n: initialOpen } : null);
  const power = usePowerDown(onShutdown);
  const [watering, setWatering] = React.useState(false);
  const [pending, fire] = useOneAtATime();
  const statusCol = (RACK_STATUS[rackStatus] || RACK_STATUS[RACK.OPERATIONAL]).lcd;
  const current = open ? shelves.find(s=>s.n===open.n) : null;
  // The zone is busy for the whole cycle, fill and drain-back alike: Water
  // Now and Drain hide, and Stop is offered instead.
  const busy = !!(current && isCycling(current.status));
  // `watering` is set only once the backend accepted the command, and clears
  // as soon as the engine reports the zone busy (or after a short grace
  // period if it never does, e.g. the cycle was queued).
  React.useEffect(()=>{
    if(!watering) return;
    if(busy){ setWatering(false); return; }
    const t = setTimeout(()=>setWatering(false), 5000);
    return ()=>clearTimeout(t);
  }, [watering, busy]);
  React.useEffect(()=>{ if(!current) setWatering(false); }, [current]);
  const key = current ? current.zoneKey : null;
  const doWater = ()=>{ if(busy) return; fire(onWater, key, ()=>setWatering(true)); };
  const doDrain = ()=>{ if(busy) return; fire(onDrain, key); };
  const doPurge = ()=>{ if(busy) return; fire(onPurge, key); };
  // Stop also takes a waiting shelf back out of the queue.
  const doStop = ()=>{ fire(onStop, key, ()=>setWatering(false)); };
  // One status line carries offline, the e-stop, lockouts and maintenance,
  // so no extra banner competes with the three plates for height. An e-stop
  // or a latched lockout names itself, and a tap opens the reset.
  const needsReset = connection!=='offline' && (estop || latched.length>0);
  const [resetAsk, setResetAsk] = React.useState(false);
  const doReset = async ()=>{ setResetAsk(false); await onSafetyReset(); };
  const statusText = connection==='offline' ? 'Controller Offline'
    : estop ? 'Emergency Stop · tap to reset'
    : latched.length ? 'Locked Out · ' + lockoutWords(latched) + ' · tap to reset'
    : rackStatus===RACK.LOCKED_OUT ? 'System Locked Out' + (lockouts.length ? ' · ' + lockoutWords(lockouts) : '')
    : 'System ' + rackStatus + (maintenance && rackStatus!==RACK.MAINTENANCE ? ' · maintenance' : '');

  return (
    <div className={"rack-screen"+(theme==='light'?' light':'')}>
      <RackFrame/>

      {onThemeToggle && !current && (
        <button className="plates-themebtn" onClick={onThemeToggle}
          aria-label={theme==='light'?'Switch to dark':'Switch to limestone'}>
          <ThemeIcon theme={theme} size={20}/>
        </button>
      )}
      <div className="plates-inner">
        <div className="plates-mast">
          <div className="plates-eye"><span className="st"></span>Dept. of Forestry · Field Station<span className="st"></span></div>
          {/* Hold the title 3 s for the power-down popup. */}
          <div className="plates-ttl plates-hold" {...power.hold}>Propagation Unit · No. 01</div>
        </div>
        <div className="plates-div"><span className="ln"></span><span className="dia"></span><span className="ln"></span></div>
        <div className="plates-sub">
          <span className="date"><span className="k">Day</span><b>{day}</b></span>
          <span className={'plates-status'+(statusText.length>24?' long':'')} style={{color:(connection==='offline'||needsReset)?'var(--oxblood-l)':statusCol, cursor:needsReset?'pointer':undefined}}
            onClick={needsReset ? ()=>setResetAsk(true) : undefined} role={needsReset?'button':undefined}><span className="d"></span>{statusText}</span>
          <span className="time"><span className="k">Time</span><b>{clock}</b></span>
        </div>

        {/* The last rejected command, over the status row. */}
        {toast && (
          <div className="rack-toast" onClick={onDismissToast} role="status">
            <span className="d"></span>{toast.text}
          </div>
        )}

        <div className={connection==='offline'?'rk-stale':''} style={{flex:1,display:'flex',flexDirection:'column'}}>
        <div className="plates-plates">{shelves.map(s=> <Plate key={s.n} s={s} onOpen={setOpen}/> )}</div>
        </div>

        <div className="plates-resv">
          <div className="lab"><span className="ln"></span>Reservoir · {TANK_L} L Tank<span className="ln"></span></div>
          <div className="plates-measure"><i style={{width:(reservoirOnline?reservoir:0)+'%'}}></i><div className="tk"></div><div className="floor" title={`lockout floor · ${reservoirCutoff}%`} style={{left:reservoirCutoff+'%'}}></div></div>
          {/* A stale level probe reads "— %" and "sensor offline"; litres and
              days are estimates. */}
          {reservoirOnline
            ? <div className="pct"><b>{reservoir}%</b> · est. {tankLiters(reservoir)} L on hand · est. {tankDays(reservoir)} days</div>
            : <div className="pct"><b>— %</b> · level sensor offline</div>}
        </div>
      </div>

      {current && <PlateDetail s={current} watering={watering} busy={busy} pending={pending} theme={theme} onBack={()=>setOpen(null)} onWater={doWater} onDrain={doDrain} onPurge={doPurge} onCancel={doStop} onStop={doStop}
        onLight={onLight} onFan={onFan} rack={rack}
        maintenance={maintenance} onSetMaintenance={onSetMaintenance} onSetEnabled={onSetEnabled} connection={connection} lastSync={lastSync}/>}
      {/* The toast also shows over the detail screen. */}
      {current && toast && (
        <div className="rack-toast over" onClick={onDismissToast} role="status"><span className="d"></span>{toast.text}</div>
      )}
      <PowerDownPopup power={power}
        cancelButton={{ className:'plates-plaque', style:{justifyContent:'center'} }}
        confirmButton={{ className:'plates-wbtn plates-dbtn', style:{padding:'10px 20px',color:'var(--ochre-l)',borderColor:'var(--ochre-l)'} }}/>
      {resetAsk && (
        <RackPopup tone="var(--oxblood-l)" maxWidth={460} onClose={()=>setResetAsk(false)}
          title="Reset safety?"
          actions={
            <div style={{display:'flex',gap:10,justifyContent:'center'}}>
              <button className="plates-plaque" style={{justifyContent:'center'}} onClick={()=>setResetAsk(false)}>Cancel</button>
              <button className="plates-wbtn plates-dbtn" style={{padding:'10px 20px',color:'var(--oxblood-l)',borderColor:'var(--oxblood-l)'}} onClick={doReset}>Reset</button>
            </div>
          }>
          {estop
            ? 'Clears the emergency stop. Automation resumes.'
            : 'Clears the latched lockout (' + lockoutWords(latched) + '). ' + latchWhy(latched) + ' Look at the pump, the tray and the reservoir first.'}
        </RackPopup>
      )}
    </div>
  );
}
