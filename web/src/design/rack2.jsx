import React from 'react';
import { PG } from './data.jsx';
import { LockScreen } from './flows.jsx';
import { DialG, Drop } from './rack3.jsx';

// pgui-rack2.jsx — ROUND 2: sculptural instrument-panel treatment.
// Same functionality (tap shelf → detail, Water Now, reservoir, two layouts)
// re-imagined as a flat, bilaterally-symmetric apparatus face: framed,
// engraved labels, needle dials, diamond ornaments. Honors the layout tweak.

const SC2 = {
  Healthy:'var(--rk2-accent)', Monitoring:'var(--ochre-l)', Watering:'var(--river-l)',
  Draining:'var(--river-l)', Queued:'var(--river-l)', // live-edit (ebb-flow); Queued 2026-11-13
  Dry:'var(--ochre-l)', 'Sensor Fault':'var(--oxblood-l)', Inactive:'var(--sfaint)',
  Maintenance:'var(--ochre-l)', Disabled:'var(--sfaint)', // change 2
  'Locked Out':'var(--oxblood-l)' // audit 3.11
};
const RS2 = {
  Operational:'var(--rk2-accent)', Watering:'var(--river-l)', Draining:'var(--river-l)', // live-edit (ebb-flow)
  Fault:'var(--oxblood-l)', Maintenance:'var(--ochre-l)', 'Locked Out':'var(--oxblood-l)' // audit 3.11
};

// Audit 3.2: the engine's cycle phase, in the panel's own words.
const CYCLE_LABEL = {
  precheck:'Prechecks', opening_valve:'Opening valve', starting_pump:'Starting pump',
  flooding:'Pump active · valve open', stopping_pump:'Stopping pump',
  draining:'Draining · valve open · pump off', closing_valve:'Closing valve',
};
function cycleLabel(cycle, fallback){
  if(!cycle) return fallback;
  const txt = CYCLE_LABEL[cycle.state] || cycle.state || fallback;
  return cycle.duration ? `${txt} · ${cycle.duration} s` : txt;
}
const fmtUntil = (iso)=>{ const d=new Date(iso); return isNaN(d) ? '' : String(d.getHours()).padStart(2,'0')+':'+String(d.getMinutes()).padStart(2,'0'); };
// Audit 3.11: no target band without a moisture rule.
const targetText = (s)=> s.hasRule===false ? 'Target · not set' : `Target · ${s.lo}–${s.hi}`;
const tempText = (s)=> s.temp>0 ? `${s.temp}°F` : '—';

// flat dial — 270° sweep, engraved ticks, target band. Two readouts:
// needle (home plates) or marker + center-readout (shelf detail). The refined
// marker treatment is claude-design's (v1 handoff), wired here to live bands.
// Why a latched pump lockout latched, for the reset prompt.
const latchWhy = (latched)=> latched.includes('pump_no_flow')
  ? 'It latched because the pump ran for a minute and the reservoir level did not go down.'
  : 'It latched because the pump ran past its limit.';
const DETAIL_DIAL = 96; // shelf-detail dial G, px

function DialGauge({ value, lo, hi, accent, size=82, active=true, marker=false, bg='#2A443F' }){
  const cx=size/2, cy=size/2, r=size/2-6, start=135, sweep=270;
  const pol=(deg,rr)=>{const a=deg*Math.PI/180;return [cx+rr*Math.cos(a), cy+rr*Math.sin(a)];};
  const ticks=[];
  for(let i=0;i<=10;i++){
    const deg=start+sweep*(i/10), major=i%5===0;
    const [x1,y1]=pol(deg,r), [x2,y2]=pol(deg,r-(major?8:5));
    ticks.push(<line key={i} x1={x1.toFixed(1)} y1={y1.toFixed(1)} x2={x2.toFixed(1)} y2={y2.toFixed(1)} stroke="var(--sline)" strokeWidth={major?1.4:0.8}/>);
  }
  const arc=(d0,d1,rr)=>{const [x0,y0]=pol(d0,rr),[x1b,y1b]=pol(d1,rr);const large=(d1-d0)>180?1:0;
    return `M${x0.toFixed(1)} ${y0.toFixed(1)} A${rr} ${rr} 0 ${large} 1 ${x1b.toFixed(1)} ${y1b.toFixed(1)}`;};
  const v=Math.max(0,Math.min(100,value));
  const ndeg=start+sweep*(v/100), [nx,ny]=pol(ndeg,r-7);
  const [mo,moy]=pol(ndeg,r+3), [mi,miy]=pol(ndeg,r-7), [dx,dy]=pol(ndeg,r-3);
  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} style={{display:'block',margin:'0 auto'}}>
      <circle cx={cx} cy={cy} r={r} fill="none" stroke="var(--sline-soft)" strokeWidth="1"/>
      {active && <path d={arc(start+sweep*(lo/100), start+sweep*(hi/100), r-3)} fill="none" stroke={accent} strokeWidth={marker?4.5:2.5} opacity={marker?0.9:0.45} strokeLinecap="butt"/>}
      {ticks}
      {active && !marker && <line x1={cx} y1={cy} x2={nx.toFixed(1)} y2={ny.toFixed(1)} stroke={accent} strokeWidth="2.2" strokeLinecap="round"/>}
      {active && !marker && <circle cx={cx} cy={cy} r="3.2" fill={accent}/>}
      {active && marker && <line x1={mo.toFixed(1)} y1={moy.toFixed(1)} x2={mi.toFixed(1)} y2={miy.toFixed(1)} stroke="var(--sink)" strokeWidth="2.4" strokeLinecap="round"/>}
      {active && marker && <circle cx={dx.toFixed(1)} cy={dy.toFixed(1)} r="4.2" fill={accent} stroke={bg} strokeWidth="1.6"/>}
      {!active && <circle cx={cx} cy={cy} r="3.2" fill="var(--sfaint)"/>}
    </svg>
  );
}

// 2026-11-14 (Austin, after a night on the list face: "everything is far too
// small … back to the v2 of our original design, but with the oxblood
// dials"). The plate is the "Out of curiosity" mockup from the exploration
// page: common names, Latin beneath, dial G maxed to its box, the reading,
// temp · EC, a status tag with the drop glyph for water states. TARGET gone.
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
const WATER_STATES = { Watering:1, Draining:1, Queued:1 };
function Plate({ s, onOpen }){
  const col = SC2[s.status] || 'var(--sfaint)';
  const box = React.useRef(null);
  const size = useBoxSize(box) || 120;
  const vacant = !s.active && !s.assigned;
  const status = vacant ? 'Vacant' : (s.queued ? 'Queued' : s.status);
  const chip = status==='Dry' && s.nextCheck ? `Dry · next ${s.nextCheck}` : status;
  // One species per line (two names always fit; a 38-character pair never did).
  const lines = (txt, sep) => String(txt || '').split(sep).map(t => t.trim()).filter(Boolean);
  const common = vacant ? ['Vacant Bay'] : lines(s.species, ' + ');
  const latin = vacant ? ['No specimen'] : lines(s.latin, ' · ');
  return (
    <div className={'rk2-plate'+(vacant?' vacant':'')} onClick={()=>!vacant && onOpen(s)}>
      <div className="ph">Shelf · {s.n}</div>
      <div className="cn" style={vacant?{color:'var(--sfaint)'}:undefined}>{common.map((t,i)=><span key={i}>{t}</span>)}</div>
      <div className="lt">{latin.length ? latin.map((t,i)=><span key={i}>{t}</span>) : <span>&nbsp;</span>}</div>
      <div className="dial" ref={box}>
        <DialG value={s.moisture} lo={s.lo} hi={s.hi} active={!!s.probe && !vacant} hasBand={s.hasRule!==false} size={size}/>
      </div>
      {s.probe && !vacant
        ? <div className="rd">{s.moisture} <small>%VWC</small></div>
        : <div className="rd noprobe" style={vacant?{color:'var(--sfaint)'}:undefined}>{vacant ? 'standby' : 'no probe'}</div>}
      <div className="tp">{vacant ? '\u00a0' : `${tempText(s)} · EC ${s.ec!=null ? s.ec : '—'}`}</div>
      <div className="tag" style={{color: vacant ? 'var(--sfaint)' : col}}>
        {WATER_STATES[status] ? <Drop hollow={status==='Queued'}/> : <span className="d"></span>}{chip}
      </div>
    </div>
  );
}

function Ledger({ shelves, onOpen }){
  return (
    <div className="rk2-ledger">
      <div className="rk2-lhead">
        <div>Shelf</div><div>Specimen</div><div>Moisture</div><div>Root Zone Temp</div><div>Status</div>
      </div>
      {shelves.map(s=>{
        const col=SC2[s.status] || 'var(--sfaint)';
        const inBand=s.moisture>=s.lo && s.moisture<=s.hi;
        if(!s.active && !s.assigned) return ( // change 2: only truly-empty bays
          <div className="rk2-lrow vacant" key={s.n}>
            <div><span className="rn" style={{color:'var(--sfaint)'}}>{s.n}</span></div>
            <div style={{gridColumn:'2 / -1',fontFamily:'Newsreader',fontStyle:'italic',fontSize:14}}>Vacant bay — unassigned</div>
          </div>
        );
        return (
          <div className="rk2-lrow" key={s.n} onClick={()=>onOpen(s)}>
            <div><span className="rn">{s.n}</span></div>
            <div><span className="sp">{s.species}{s.latin ? <small><em>{s.latin}</em></small> : null}</span></div>
            <div>
              <div style={{width:'100%'}}>
                <div className="rk2-mini"><i style={{width:s.moisture+'%',background:inBand?col:'var(--ochre-l)'}}></i>
                  <span className="tg" style={{left:s.lo+'%'}}></span><span className="tg" style={{left:s.hi+'%'}}></span></div>
                <div style={{fontSize:9,letterSpacing:'0.06em',color:'var(--sdim)',marginTop:5}}>{s.probe ? s.moisture+'%' : 'no probe'} · {s.hasRule===false ? 'not set' : `${s.lo}–${s.hi}`}</div>
              </div>
            </div>
            <div style={{fontSize:12,color:'var(--sink)'}}>{tempText(s)}</div>
            <div><span className="rk2-tag2" style={{color:col}}><span className="d"></span>{s.status}</span></div>
          </div>
        );
      })}
    </div>
  );
}

function Detail2({ s, onBack, onWater, onDrain, onPurge, onCancel, onStop, watering, busy=false, pending=false, theme, onLight, onFan, fanOverride=null, maintenance, onSetMaintenance, onSetEnabled, connection='online', lastSync='—' }){
  const col = watering ? 'var(--river-l)' : (SC2[s.status] || 'var(--sfaint)');
  const label = watering ? 'Watering' : s.status;
  const sev = watering ? PG.STATUS['Watering'].sev : (PG.STATUS[s.status] || PG.STATUS.Inactive).sev;
  // change 2: a disabled shelf can't be watered (engine rejects it); a manual
  // water while maintenance is on asks first.
  const disabled = !s.active;
  // Audit 3.6: offline → every control is inert and says so.
  const offline = connection==='offline';
  const [confirmWater, setConfirmWater] = React.useState(false);
  // Drain chooser (Austin, 2026-11-13): one Drain button; a tap swaps the row
  // for Purge (the shelf's purge_seconds) / Drain (full drain-back) / Cancel,
  // so a hand purge costs no extra permanent control.
  const [chooseDrain, setChooseDrain] = React.useState(false);
  // Service popup (Austin, 2026-11-15): Disable Shelf and Maintenance used to
  // sit as two plaques under the water row and fell off the 480-px panel once
  // the drain chooser opened. Now they live behind an easter egg like the
  // power-down: press and hold the soil-moisture dial for 3 s.
  const [service, setService] = React.useState(false);
  const svcRef = React.useRef(null);
  const svcStart = ()=>{ if(svcRef.current) return; svcRef.current = setTimeout(()=>{ svcRef.current = null; setService(true); }, 3000); };
  const svcEnd = ()=>{ if(svcRef.current){ clearTimeout(svcRef.current); svcRef.current = null; } };
  React.useEffect(()=>{ if(busy||offline||disabled||pending) setChooseDrain(false); }, [busy, offline, pending]);
  const purgeSec = s.raw && s.raw.purgeSec ? s.raw.purgeSec : 0;
  const drainMin = s.raw && s.raw.drainMin ? s.raw.drainMin : 0;
  const fmtSecs = (sec)=> sec>=120 ? `${Math.round(sec/60)} min` : `${sec} s`;
  const tapWater = ()=>{ if(offline||pending) return; if(maintenance){ setConfirmWater(true); } else { onWater && onWater(); } };
  const guard = (fn)=>(...a)=>{ if(offline) return; fn && fn(...a); };
  const tN = (s.temp-60)/30*100;
  // marker-dot ring colour blends into the panel so the dot reads as "on top".
  const dbg = theme==='light' ? '#E7DFCA' : '#243029';
  // Live-wired: lighting is rack-wide (one relay), fans are a single-speed
  // ganged circuit — both render from live state, not local state.
  const lightOn = s.light;
  const fanOn = !!s.fan;
  // 2026-11-17: three-way switches. The lit button is the MODE (a manual
  // override, or Auto = on the schedule); the line beside it says what the
  // relay is doing now. Before this the panel had no way back to Auto.
  const lightMode = s.lightOverride ? s.lightOverride.mode : 'auto';
  const fanMode = fanOverride ? fanOverride.mode : 'auto';
  const forced = (o, relayOn)=>`Forced ${o.mode}${o.until ? ' until '+fmtUntil(o.until) : ''}`
    + (relayOn !== (o.mode==='on') ? ` · relay is ${relayOn?'on':'off'}` : '');
  return (
    <div className={"rk2-detail"+(theme==='light'?' light':'')}>
      <div className="rk2-grain"></div>
      <div className="rk2-frame"></div><div className="rk2-frame inner"></div>
      <span className="rk2-corner tl"></span><span className="rk2-corner tr"></span>
      <span className="rk2-corner bl"></span><span className="rk2-corner br"></span>
      <div className="rk2-dinner">
        <div className="rk2-dtop">
          <button className="rk2-plaque" onClick={onBack}>‹ Return</button>
          {/* An armed post-drain purge sits in the spare middle of the top row
              (no extra line — the 480-px panel has none to give) so nobody
              purges by hand what the engine is about to do anyway. */}
          {!offline && !busy && !disabled && s.purgeDue ? (
            <span className="rk2-purgedue">Auto purge · {fmtSecs(s.purgeDue.seconds)} at {fmtUntil(s.purgeDue.at)}</span>
          ) : null}
          <span className="rk2-plaque" style={{color:col,borderColor:col}}><span style={{width:6,height:6,background:col,transform:'rotate(45deg)',display:'inline-block'}}></span>{label} · {sev}</span>
        </div>
        <div className="rk2-dname">
          <div className="nm">{s.species}{s.latin ? <em className="lat"> {s.latin}</em> : null}</div>
          <div className="tg">Shelf {s.n}{s.latin ? <React.Fragment> · <em>{s.latin}</em></React.Fragment> : null}</div>
        </div>
        {/* Austin, 2026-11-28: the same dial as the home plates (dial G, the
            oxblood needle) for all three, the reading beside it. Temp spans
            60–90 °F and EC 0–3000 µS/cm along the sweep. no-probe → no
            needle, dimmed dash. */}
        <div className="rk2-dial3">
          <div className="rk2-dcell rk2-hold" onPointerDown={svcStart} onPointerUp={svcEnd} onPointerLeave={svcEnd} onPointerCancel={svcEnd} onContextMenu={e=>e.preventDefault()}>
            <div className="k">Soil Moisture</div>
            <div className="rk2-dwrap">
              <DialG value={s.moisture} lo={s.lo} hi={s.hi} active={!!s.probe} hasBand={s.hasRule!==false} size={DETAIL_DIAL}/>
              <div className="rk2-readout">{s.probe ? <React.Fragment><b>{s.moisture}</b><small>%VWC</small></React.Fragment> : <b className="np">—</b>}</div>
            </div>
            <div className="rk2-dtgt">{s.hasRule===false ? <span className="np">Target · not set</span> : <React.Fragment>Target · <b>{s.lo}–{s.hi}%</b></React.Fragment>}</div>
          </div>
          <div className="rk2-dcell">
            <div className="k">Root Zone Temp</div>
            <div className="rk2-dwrap">
              <DialG value={tN} lo={s.tempBand?(s.tempBand[0]-60)/30*100:0} hi={s.tempBand?(s.tempBand[1]-60)/30*100:0} active={s.temp>0} hasBand={!!s.tempBand} size={DETAIL_DIAL} unit="°F" nums={['60','75','90']} label={`${s.temp} °F`}/>
              <div className="rk2-readout">{s.temp>0 ? <React.Fragment><b>{s.temp}</b><small>°F</small></React.Fragment> : <b className="np">—</b>}</div>
            </div>
            <div className="rk2-dtgt">{s.tempBand ? <React.Fragment>Band · <b>{s.tempBand[0]}–{s.tempBand[1]}°F</b></React.Fragment> : <span className="np">Band · not set</span>}</div>
          </div>
          <div className="rk2-dcell">
            <div className="k">Substrate EC</div>
            <div className="rk2-dwrap">
              {/* dial spans 0–3000 µS/cm — the working range for propagation
                  substrate; the probe itself reads to 20,000. */}
              <DialG value={s.ec!=null ? Math.min(100,(s.ec/3000)*100) : 0} lo={s.ecBand?(s.ecBand[0]/3000)*100:0} hi={s.ecBand?(s.ecBand[1]/3000)*100:0} active={s.ec!=null} hasBand={!!s.ecBand} size={DETAIL_DIAL} unit="µS" nums={['0','1.5k','3k']} label={`${s.ec} µS/cm`}/>
              <div className="rk2-readout">{s.ec!=null ? <React.Fragment><b>{s.ec}</b><small>µS/cm</small></React.Fragment> : <b className="np">—</b>}</div>
            </div>
            {/* keep µS/cm out of the caption's text-transform:uppercase — µ
                uppercases to Μ (mu) and the unit misreads as mS/cm. */}
            <div className="rk2-dtgt">{s.ecBand ? <React.Fragment>Band · <b>{s.ecBand[0]}–{s.ecBand[1]} <span style={{textTransform:'none'}}>µS/cm</span></b></React.Fragment> : <span className="np">Band · not set</span>}</div>
          </div>
        </div>
        <div className="rk2-controls2">
          <div className="rk2-light">
            {/* audit 3.10: a manual override is visible wherever lights are toggled */}
            <div className="ll"><span className="k">Lighting · Rack</span><span className="ph">{s.lightOverride ? forced(s.lightOverride, lightOn) : `${s.on} – ${s.off} · ${lightOn?'on':'off'} now`}</span></div>
            <div className="rk2-seg three">
              <button className={lightMode==='on'?'on':''} disabled={offline} onClick={guard(()=>onLight && onLight(true))}>On</button>
              <button className={lightMode==='off'?'on':''} disabled={offline} onClick={guard(()=>onLight && onLight(false))}>Off</button>
              <button className={lightMode==='auto'?'on':''} disabled={offline} onClick={guard(()=>onLight && onLight('auto'))}>Auto</button>
            </div>
          </div>
          <div className="rk2-light">
            <div className="ll"><span className="k">Fans · Rack</span><span className="ph">{fanOverride ? forced(fanOverride, fanOn) : `Circulation · ${fanOn?'on':'off'} now`}</span></div>
            <div className="rk2-seg three">
              <button className={fanMode==='on'?'on':''} disabled={offline} onClick={guard(()=>onFan && onFan(true))}>On</button>
              <button className={fanMode==='off'?'on':''} disabled={offline} onClick={guard(()=>onFan && onFan(false))}>Off</button>
              <button className={fanMode==='auto'?'on':''} disabled={offline} onClick={guard(()=>onFan && onFan('auto'))}>Auto</button>
            </div>
          </div>
        </div>
        <div className="rk2-water">
          {offline ? (
            // audit 3.6: the detail screen says it is offline instead of looking live
            <div className="rk2-plaque rk2-offline" style={{justifyContent:'center',width:'100%'}}>Controller offline — last reading {lastSync}</div>
          ) : busy ? (
            // audit 3.2/3.3/3.4: the zone is Watering/Draining — real phase text
            // from the engine, and Stop is the only irrigation control offered.
            <div className="rk2-wrow busy">
              <div className="rk2-pump"><div className="tk"></div><span className="lbl">{cycleLabel(s.cycle, s.status==='Draining' ? 'Draining' : 'Cycle running')}</span></div>
              <button className="rk2-wbtn rk2-dbtn rk2-stop" disabled={pending} onClick={()=>onStop && onStop()} title="Stop this cycle: pump off, valve closed">Stop</button>
            </div>
          ) : s.queued ? (
            // Queued (Austin, 2026-11-13): the shelf is waiting behind another
            // cycle — say so, and let it be taken back out of the queue.
            <div className="rk2-wrow busy">
              <div className="rk2-pump"><div className="tk"></div><span className="lbl">{`${s.queued.kind} queued${s.queued.behind ? ` · after Shelf ${s.queued.behind}` : ''}`}</span></div>
              <button className="rk2-wbtn rk2-dbtn rk2-stop" disabled={pending} onClick={()=>onCancel && onCancel()} title="Remove this shelf from the irrigation queue">Cancel</button>
            </div>
          ) : watering ? (
            <div className="rk2-pump"><div className="tk"></div><span className="lbl">{cycleLabel(s.cycle, 'Cycle accepted · starting')}</span></div>
          ) : disabled ? (
            <div className="rk2-plaque" style={{justifyContent:'center',width:'100%',color:'var(--sfaint)'}}>Shelf disabled — hold the moisture dial to enable</div>
          ) : chooseDrain ? (
            <div className="rk2-wrow choose">
              <button className="rk2-wbtn rk2-dbtn" disabled={pending || !purgeSec} onClick={()=>{ setChooseDrain(false); if(onPurge) onPurge(); }}
                title="Open valve briefly, pump off, to clear trickle-down">Purge{purgeSec ? <small> · {fmtSecs(purgeSec)}</small> : <small> · off</small>}</button>
              <button className="rk2-wbtn rk2-dbtn" disabled={pending} onClick={()=>{ setChooseDrain(false); if(onDrain) onDrain(); }}
                title="Open valve for the full drain-back time, pump off">Drain{drainMin ? <small> · {drainMin} min</small> : null}</button>
              <button className="rk2-wbtn rk2-dbtn rk2-cancel" onClick={()=>setChooseDrain(false)}>Cancel</button>
            </div>
          ) : (
            <div className="rk2-wrow">
              <button className="rk2-wbtn" disabled={pending} onClick={tapWater}><span className="d"></span>{pending ? 'Sending…' : 'Water Now'}<span className="d"></span></button>
              {/* Drain (Austin, 2026-11-10): valve open for the drain-back time, pump locked off —
                  for a tray left full by an interrupted cycle. Since 2026-11-13 a
                  tap opens the Purge / Drain chooser above. */}
              <button className="rk2-wbtn rk2-dbtn" disabled={pending} onClick={()=>{ if(!pending) setChooseDrain(true); }} title="Purge or drain this tray (pump stays off)">Drain</button>
            </div>
          )}

        </div>
      </div>
      {service && (
        <div className="rk2-confirm-back" onClick={()=>setService(false)}
          style={{position:'absolute',inset:0,zIndex:30,background:'rgba(11,9,7,0.8)',backdropFilter:'blur(2px)',display:'flex',alignItems:'center',justifyContent:'center'}}>
          <div onClick={e=>e.stopPropagation()}
            style={{background:'#1B1812',border:'1.5px solid var(--ochre-l)',borderRadius:10,padding:'22px 24px',maxWidth:460,textAlign:'center',color:'var(--lcd)'}}>
            <div style={{fontFamily:'"Zilla Slab",serif',fontWeight:900,fontSize:18,marginBottom:8,color:'var(--ochre-l)'}}>Shelf {s.n} · Service</div>
            <div style={{fontFamily:'"Newsreader",serif',fontSize:15,lineHeight:1.5,marginBottom:18}}>
              {disabled ? 'This shelf is out of automation.' : 'Take this shelf out of automation,'}{' '}
              {maintenance ? 'The rack is in maintenance mode.' : 'or put the whole rack into maintenance.'}
            </div>
            <div style={{display:'flex',gap:10,justifyContent:'center',flexWrap:'wrap'}}>
              <button className="rk2-plaque" style={{justifyContent:'center'}} onClick={()=>setService(false)}>Cancel</button>
              <button className="rk2-plaque" style={{justifyContent:'center'}} disabled={offline}
                onClick={guard(()=>{ setService(false); onSetEnabled && onSetEnabled(s.n, disabled); })}>
                {disabled ? 'Enable Shelf' : 'Disable Shelf'}
              </button>
              <button className="rk2-plaque" style={{justifyContent:'center',...(maintenance?{color:'var(--ochre-l)',borderColor:'var(--ochre-l)'}:{})}} disabled={offline}
                onClick={guard(()=>{ setService(false); onSetMaintenance && onSetMaintenance(!maintenance); })}>
                {maintenance ? 'Exit Maintenance' : 'Maintenance'}
              </button>
            </div>
          </div>
        </div>
      )}
      {/* change 2: confirm a hand-water while maintenance mode is on. */}
      {confirmWater && (
        <div className="rk2-confirm-back" onClick={()=>setConfirmWater(false)}
          style={{position:'absolute',inset:0,zIndex:30,background:'rgba(11,9,7,0.8)',backdropFilter:'blur(2px)',display:'flex',alignItems:'center',justifyContent:'center'}}>
          <div onClick={e=>e.stopPropagation()}
            style={{background:'#1B1812',border:'1.5px solid var(--ochre-l)',borderRadius:10,padding:'22px 24px',maxWidth:420,textAlign:'center',color:'var(--lcd)'}}>
            <div style={{fontFamily:'"Zilla Slab",serif',fontWeight:900,fontSize:18,marginBottom:8,color:'var(--ochre-l)'}}>Maintenance mode is on</div>
            <div style={{fontFamily:'"Newsreader",serif',fontSize:15,lineHeight:1.5,marginBottom:18}}>Water Shelf {s.n} by hand anyway? Automation stays suspended.</div>
            <div style={{display:'flex',gap:10,justifyContent:'center'}}>
              <button className="rk2-plaque" style={{justifyContent:'center'}} onClick={()=>setConfirmWater(false)}>Cancel</button>
              <button className="rk2-wbtn" style={{padding:'10px 20px'}} onClick={()=>{ setConfirmWater(false); onWater && onWater(); }}>Water Now</button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

function RackDisplay2({ shelves, reservoir, reservoirOnline=true, rackStatus, lockouts=[], layout, clock, day, onWater, onDrain, onPurge, onStop, onShutdown, onLight, onFan, fanOverride=null, estop=false, latched=[], onSafetyReset, reservoirFloor=20, theme, locked, connection='online', onUnlock, initialOpen, onThemeToggle, maintenance=false, onSetMaintenance, onSetEnabled, toast=null, onDismissToast, lastSync='—' }){
  const [open, setOpen] = React.useState(initialOpen ? { n: initialOpen } : null);
  // Easter egg (Austin, 2026-11-10): press and hold the title for 3 s to get
  // the power-down popup. Nothing visible, nothing to
  // bump by accident. 'idle' | 'ask' | 'down'
  const [power, setPower] = React.useState('idle');
  const holdRef = React.useRef(null);
  const holdStart = () => { if (holdRef.current) return; holdRef.current = setTimeout(() => { holdRef.current = null; setPower('ask'); }, 3000); };
  const holdEnd = () => { if (holdRef.current) { clearTimeout(holdRef.current); holdRef.current = null; } };
  const doShutdown = async () => {
    setPower('down');
    const ok = onShutdown ? await onShutdown() : false;
    if (ok === false) setPower('idle');
  };
  const [watering, setWatering] = React.useState(false);
  const [pending, setPending] = React.useState(false);
  const pendingRef = React.useRef(false);
  const statusCol = RS2[rackStatus] || RS2.Operational;
  const current = open ? shelves.find(s=>s.n===open.n) : null;
  // Audit 3.4: the zone is busy for the whole cycle, fill and drain-back
  // alike — Water Now and Drain both hide, Stop is offered instead.
  const busy = !!(current && (current.status==='Watering' || current.status==='Draining'));
  // Audit 3.2: `watering` is only set once the backend accepted the command,
  // and clears as soon as the engine reports the zone busy (or after a short
  // grace period if it never does — e.g. the cycle was queued).
  React.useEffect(()=>{
    if(!watering) return;
    if(busy){ setWatering(false); return; }
    const t = setTimeout(()=>setWatering(false), 5000);
    return ()=>clearTimeout(t);
  }, [watering, busy]);
  React.useEffect(()=>{ if(!current) setWatering(false); }, [current]);
  // One in-flight irrigation command at a time; the button that fired stays
  // inert until its promise settles (success or rejection).
  const fire = (fn, shelf, onOk)=>{
    if(pendingRef.current || !fn || !shelf) return;
    pendingRef.current = true; setPending(true);
    Promise.resolve(fn(shelf))
      .then((ok)=>{ if(ok && onOk) onOk(); })
      .catch(()=>{})
      .then(()=>{ pendingRef.current = false; setPending(false); });
  };
  const doWater = ()=>{ if(busy) return; fire(onWater, current, ()=>setWatering(true)); };
  const doDrain = ()=>{ if(busy) return; fire(onDrain, current); };
  const doPurge = ()=>{ if(busy) return; fire(onPurge, current); };
  const doStop = ()=>{ fire(onStop, current, ()=>setWatering(false)); };
  // Cancel a queued request: the engine's stop dequeues a waiting shelf (2026-11-13).
  const doCancel = ()=>{ fire(onStop, current, ()=>setWatering(false)); };
  // Audit 3.7/3.11: one status line carries offline / lockouts / maintenance,
  // so no extra banner competes with the three plates for height.
  // 2026-11-17: the panel could neither show an emergency stop (it read
  // "System Fault") nor clear one, nor clear a latched pump lockout. The
  // status line now names it and a tap opens the reset.
  const needsReset = connection!=='offline' && (estop || latched.length>0);
  const [resetAsk, setResetAsk] = React.useState(false);
  const doReset = async ()=>{ setResetAsk(false); if (onSafetyReset) await onSafetyReset(); };
  const statusText = connection==='offline' ? 'Controller Offline'
    : estop ? 'Emergency Stop · tap to reset'
    : latched.length ? 'Locked Out · ' + latched.join(', ').replace(/_/g,' ') + ' · tap to reset'
    : rackStatus==='Locked Out' ? 'System Locked Out' + (lockouts.length ? ' · ' + lockouts.join(', ').replace(/_/g,' ') : '')
    : 'System ' + rackStatus + (maintenance && rackStatus!=='Maintenance' ? ' · maintenance' : '');

  return (
    <div className={"rk2-screen"+(theme==='light'?' light':'')}>
      <div className="rk2-grain"></div>
      <div className="rk2-frame"></div><div className="rk2-frame inner"></div>
      <span className="rk2-corner tl"></span><span className="rk2-corner tr"></span>
      <span className="rk2-corner bl"></span><span className="rk2-corner br"></span>

      {onThemeToggle && !current && (
        <button className="rk2-themebtn" onClick={onThemeToggle}
          aria-label={theme==='light'?'Switch to dark':'Switch to limestone'}>
          {theme==='light'
            ? <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><path d="M20 13.5A8 8 0 1 1 10.5 4 6.5 6.5 0 0 0 20 13.5Z"/></svg>
            : <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="12" cy="12" r="4.4"/><path d="M12 2.5v2.6M12 18.9v2.6M2.5 12h2.6M18.9 12h2.6M5 5l1.8 1.8M17.2 17.2 19 19M19 5l-1.8 1.8M6.8 17.2 5 19"/></svg>}
        </button>
      )}
      <div className="rk2-inner">
        <div className="rk2-mast">
          <div className="rk2-eye"><span className="st"></span>Dept. of Forestry · Field Station<span className="st"></span></div>
          {/* Easter egg: hold the title 3 s for the power-down popup. */}
          <div className="rk2-ttl rk2-hold" onPointerDown={holdStart} onPointerUp={holdEnd} onPointerLeave={holdEnd} onPointerCancel={holdEnd} onContextMenu={e=>e.preventDefault()}>Propagation Unit · No. 01</div>
        </div>
        <div className="rk2-div"><span className="ln"></span><span className="dia"></span><span className="ln"></span></div>
        <div className="rk2-sub">
          <span className="date"><span className="k">Day</span><b>{day || '06 / 21 / 26'}</b></span>
          <span className={'rk2-status'+(statusText.length>24?' long':'')} style={{color:(connection==='offline'||needsReset)?'var(--oxblood-l)':statusCol, cursor:needsReset?'pointer':undefined}}
            onClick={needsReset ? ()=>setResetAsk(true) : undefined} role={needsReset?'button':undefined}><span className="d"></span>{statusText}</span>
          <span className="time"><span className="k">Time</span><b>{clock}</b></span>
        </div>

        {/* audit 3.1: the last rejected command, over the status row */}
        {toast && (
          <div className="rk2-toast" onClick={onDismissToast} role="status">
            <span className="d"></span>{toast.text}
          </div>
        )}

        <div className={connection==='offline'?'rk-stale':''} style={{flex:1,display:'flex',flexDirection:'column'}}>
        {layout==='roster'
          ? <Ledger shelves={shelves} onOpen={setOpen}/>
          : <div className="rk2-plates">{shelves.map(s=> <Plate key={s.n} s={s} onOpen={setOpen}/> )}</div>}
        </div>

        <div className="rk2-resv">
          <div className="lab"><span className="ln"></span>Reservoir · {PG.TANK_L} L Tank<span className="ln"></span></div>
          <div className="rk2-measure"><i style={{width:(reservoirOnline?reservoir:0)+'%'}}></i><div className="tk"></div><div className="floor" title={`lockout floor · ${reservoirFloor}%`} style={{left:reservoirFloor+'%'}}></div></div>
          {/* audit 3.9: a stale level probe reads "— %" / "sensor offline"; liters and days are estimates */}
          {reservoirOnline
            ? <div className="pct"><b>{reservoir}%</b> · est. {PG.tankLiters(reservoir)} L on hand · est. {PG.tankDays(reservoir)} days</div>
            : <div className="pct"><b>— %</b> · level sensor offline</div>}
        </div>
      </div>

      {current && <Detail2 s={current} watering={watering} busy={busy} pending={pending} theme={theme} onBack={()=>setOpen(null)} onWater={doWater} onDrain={doDrain} onPurge={doPurge} onCancel={doCancel} onStop={doStop} onLight={onLight} onFan={onFan} fanOverride={fanOverride}
        maintenance={maintenance} onSetMaintenance={onSetMaintenance} onSetEnabled={onSetEnabled} connection={connection} lastSync={lastSync}/>}
      {/* the toast also shows over the detail screen */}
      {current && toast && (
        <div className="rk2-toast over" onClick={onDismissToast} role="status"><span className="d"></span>{toast.text}</div>
      )}
      {power !== 'idle' && (
        <div className="rk2-power" onClick={()=>{ if (power==='ask') setPower('idle'); }}>
          <div onClick={e=>e.stopPropagation()}
            style={{background:'#1B1812',border:'1.5px solid var(--ochre-l)',borderRadius:10,padding:'22px 26px',maxWidth:440,textAlign:'center',color:'var(--lcd)'}}>
            {power === 'ask' ? (
              <React.Fragment>
                <div style={{fontFamily:'"Zilla Slab",serif',fontWeight:900,fontSize:18,marginBottom:8,color:'var(--ochre-l)'}}>Power down Unit 01?</div>
                <div style={{fontFamily:'"Newsreader",serif',fontSize:15,lineHeight:1.5,marginBottom:18}}>Stops any watering, switches every relay off, and shuts the controller down cleanly. Switch the power off once the screen goes dark.</div>
                <div style={{display:'flex',gap:10,justifyContent:'center'}}>
                  <button className="rk2-plaque" style={{justifyContent:'center'}} onClick={()=>setPower('idle')}>Cancel</button>
                  <button className="rk2-wbtn rk2-dbtn" style={{padding:'10px 20px',color:'var(--ochre-l)',borderColor:'var(--ochre-l)'}} onClick={doShutdown}>Shut Down</button>
                </div>
              </React.Fragment>
            ) : (
              <React.Fragment>
                <div style={{fontFamily:'"Zilla Slab",serif',fontWeight:900,fontSize:18,marginBottom:8,color:'var(--ochre-l)'}}>Shutting down</div>
                <div style={{fontFamily:'"Newsreader",serif',fontSize:15,lineHeight:1.5}}>Relays off. The screen will go dark in a few seconds.</div>
              </React.Fragment>
            )}
          </div>
        </div>
      )}
      {resetAsk && (
        <div className="rk2-power" onClick={()=>setResetAsk(false)}>
          <div onClick={e=>e.stopPropagation()}
            style={{background:'#1B1812',border:'1.5px solid var(--oxblood-l)',borderRadius:10,padding:'22px 26px',maxWidth:460,textAlign:'center',color:'var(--lcd)'}}>
            <div style={{fontFamily:'"Zilla Slab",serif',fontWeight:900,fontSize:18,marginBottom:8,color:'var(--oxblood-l)'}}>Reset safety?</div>
            <div style={{fontFamily:'"Newsreader",serif',fontSize:15,lineHeight:1.5,marginBottom:18}}>
              {estop
                ? 'Clears the emergency stop. Automation resumes.'
                : 'Clears the latched lockout (' + latched.join(', ').replace(/_/g,' ') + '). ' + latchWhy(latched) + ' Look at the pump, the tray and the reservoir first.'}
            </div>
            <div style={{display:'flex',gap:10,justifyContent:'center'}}>
              <button className="rk2-plaque" style={{justifyContent:'center'}} onClick={()=>setResetAsk(false)}>Cancel</button>
              <button className="rk2-wbtn rk2-dbtn" style={{padding:'10px 20px',color:'var(--oxblood-l)',borderColor:'var(--oxblood-l)'}} onClick={doReset}>Reset</button>
            </div>
          </div>
        </div>
      )}
      {locked && <LockScreen clock={clock} onUnlock={onUnlock}/>}
    </div>
  );
}

export { RackDisplay2, DialGauge };
