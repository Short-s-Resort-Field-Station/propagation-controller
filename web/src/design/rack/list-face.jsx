// The parked list face of the rack screen, selectable with #face-list: three
// tabbed rows, one per shelf, each with the dial, common and Latin names, the
// reading line and a status chip; the reservoir is a sight glass down the
// right edge; lights, fans, the pump relay readout and the system status sit
// along the bottom. Tapping a row slides a water-only panel in beside the
// rack. It is too small to read on the 5-inch panel, so the plates face
// (plates-face.jsx) is the default.
//
// This face has no safety reset: an emergency stop or a latched lockout shows
// as "Fault" or "Locked out" here, and is cleared from the plates face or the
// dashboard.
import React from 'react';
import { lcdColor, tankLiters, tankDays, lockoutWords } from '../vocabulary.js';
import { Dial, Drop } from '../gauges.jsx';
import { cycleText, fmtSecs, usePowerDown, useOneAtATime, PowerDownPopup, RackFrame, ThemeIcon, ModeSwitch, relayMode } from './rack-common.jsx';
import { SHELF, RACK, isCycling } from '../../common/status.js';
import { fmtClock } from '../../common/time.js';

// ---- status → glyph ---------------------------------------------------------
// The status chip borrows a shelf status for its colour and glyph.
const RACK_CHIP = {
  [RACK.OPERATIONAL]: SHELF.HEALTHY, [RACK.WATERING]: SHELF.WATERING, [RACK.DRAINING]: SHELF.DRAINING,
  [RACK.FAULT]: SHELF.SENSOR_FAULT, [RACK.MAINTENANCE]: SHELF.MAINTENANCE, [RACK.LOCKED_OUT]: SHELF.LOCKED_OUT,
};
const WATER = { [SHELF.WATERING]: 'full', [SHELF.DRAINING]: 'full', [SHELF.QUEUED]: 'hollow' };
const HOLLOW = { [SHELF.DRY]: true, [SHELF.MONITORING]: true, [SHELF.MAINTENANCE]: true, [SHELF.DISABLED]: true, [SHELF.INACTIVE]: true, [SHELF.VACANT]: true };

function Glyph({ status }) {
  const w = WATER[status];
  if (w) return <Drop hollow={w === 'hollow'}/>;
  return <span className={'list-dia' + (HOLLOW[status] ? ' o' : '')}></span>;
}
function Chip({ status, text, style }) {
  const col = lcdColor(status);
  return <span className="list-chip" style={{ color: col, borderColor: col, ...style }}><Glyph status={status}/>{text || status}</span>;
}

// ---- press-and-hold control (replaces the confirm popup) --------------------
const HOLD_MS = 1500;
function HoldBar({ label, onFire, disabled, className = '' }) {
  const [prog, setProg] = React.useState(0);
  const ref = React.useRef({ t0: 0, raf: 0, done: false });
  const stop = () => { const h = ref.current; if (h.raf) cancelAnimationFrame(h.raf); h.raf = 0; h.t0 = 0; setProg(0); };
  const tick = () => {
    const h = ref.current; if (!h.t0) return;
    const p = Math.min(1, (performance.now() - h.t0) / HOLD_MS);
    setProg(p);
    if (p >= 1) { h.t0 = 0; h.raf = 0; setProg(0); onFire(); return; }
    h.raf = requestAnimationFrame(tick);
  };
  const start = (e) => { if (disabled) return; e.preventDefault(); ref.current.t0 = performance.now(); ref.current.raf = requestAnimationFrame(tick); };
  React.useEffect(() => () => { if (ref.current.raf) cancelAnimationFrame(ref.current.raf); }, []);
  return (
    <div className={'list-hold' + (disabled ? ' off' : '') + (className ? ' ' + className : '')}
      onPointerDown={start} onPointerUp={stop} onPointerLeave={stop} onPointerCancel={stop} onContextMenu={(e) => e.preventDefault()}
      role="button" aria-disabled={!!disabled}>
      <i style={{ width: (prog * 100) + '%' }}></i>
      <span>{prog > 0 ? 'Keep holding…' : label}</span>
    </div>
  );
}

// ---- shelf row ----------------------------------------------------------------
function Row({ s, wide, sel, onOpen }) {
  const vacant = !s.active && !s.assigned;
  const status = vacant ? SHELF.VACANT : s.status;
  const busy = isCycling(s.status);
  const chipText = s.queued ? SHELF.QUEUED : status;
  let line;
  if (busy) line = cycleText(s.cycle, s.status);
  else if (s.queued) line = `${s.queued.kind} queued${s.queued.behind ? ` · after Shelf ${s.queued.behind}` : ''}`;
  else if (wide && s.probe) line = `${s.temp > 0 ? s.temp + '°F' : '—'} · EC ${s.ec != null ? s.ec : '—'}`;
  else if (wide && !vacant) line = 'no probe reading';
  else line = '';
  return (
    <div className={'list-row' + (sel ? ' sel' : '') + (vacant ? ' vacant' : '')} onClick={() => !vacant && onOpen(s)}>
      <div className="list-tab">Shelf · {s.n}</div>
      <Dial value={s.moisture} lo={s.lo} hi={s.hi} active={!!s.probe && !vacant} hasBand={s.hasRule !== false} size={wide ? 92 : 86}/>
      <div className="list-info">
        <div className="list-nm">{vacant ? 'Vacant Bay' : String(s.species || '').replace(' + ', ' · ')}</div>
        {wide && s.latin ? <div className="list-lat">{s.latin}</div> : null}
        <div className="list-v">
          <span className={'list-num' + (s.status === SHELF.DRY ? ' ochre' : '')}>{s.probe && !vacant ? s.moisture : '—'}<small>{wide ? '%VWC' : '%'}</small></span>
          {line ? <span className={'list-line' + (busy || s.queued ? ' riv' : '')}>{line}</span> : null}
          <Chip status={status} text={chipText} style={{ marginLeft: 'auto' }}/>
        </div>
      </div>
    </div>
  );
}

// ---- sight glass --------------------------------------------------------------
function Glass({ pct, online, note }) {
  return (
    <div className={'list-glass' + (note ? ' noted' : '')}>
      <span className="k">Tank</span>
      <div className="tube"><i style={{ height: (online ? pct : 0) + '%' }}></i><div className="tk"></div><div className="floor"></div></div>
      <span className="pc">{online ? pct + '%' : '— %'}</span>
      <span className="sub">{online ? `${tankLiters(pct)} L · ${tankDays(pct)} d` : 'offline'}</span>
      {note ? <span className="sub riv">{note}</span> : null}
    </div>
  );
}

// ---- slide-in shelf panel ------------------------------------------------------
function Panel({ s, onClose, onWater, onDrain, onPurge, onStop, onCancel, pending, busy, maintenance, onSetMaintenance, onSetEnabled, connection, lastSync }) {
  const offline = connection === 'offline';
  const disabled = !s.active;
  const purgeSec = s.raw && s.raw.purgeSec ? s.raw.purgeSec : 0;
  const drainMin = s.raw && s.raw.drainMin ? s.raw.drainMin : 0;
  const durMin = s.raw && s.raw.durMin ? s.raw.durMin : 0;
  const band = (b, unit) => b ? `${b[0]}–${b[1]}${unit || ''}` : 'not set';
  return (
    <div className="list-panel">
      <div className="list-prow"><span className="list-pnm">Shelf {s.n}</span><button className="list-close" onClick={onClose}>‹ Close</button></div>
      <div className="list-pcm">{String(s.species || '').replace(' + ', ' · ')}{s.latin ? <span className="list-plat">{s.latin}</span> : null}</div>
      <div className="list-vals">
        <div><span className="list-num">{s.probe ? s.moisture : '—'}<small>%</small></span><span className="k">{s.hasRule === false ? 'not set' : `${s.lo}–${s.hi}`}</span></div>
        <div><span className="list-num">{s.temp > 0 ? s.temp : '—'}<small>°F</small></span><span className="k">{band(s.tempBand)}</span></div>
        <div><span className="list-num">{s.ec != null ? s.ec : '—'}</span><span className="k"><span style={{ textTransform: 'none' }}>µS</span> · {band(s.ecBand)}</span></div>
      </div>
      {offline ? (
        <div className="list-plaque ox">Controller offline — last reading {lastSync}</div>
      ) : busy ? (
        <React.Fragment>
          <div className="list-phase"><i></i><span>{cycleText(s.cycle, s.status)}</span></div>
          <button className="list-btn stop" disabled={pending} onClick={onStop} title="Stop this cycle: pump off, valve closed">Stop</button>
        </React.Fragment>
      ) : s.queued ? (
        <React.Fragment>
          <div className="list-phase riv"><span>{s.queued.kind} queued{s.queued.behind ? ` · after Shelf ${s.queued.behind}` : ''}</span></div>
          <button className="list-btn stop" disabled={pending} onClick={onCancel} title="Remove this shelf from the irrigation queue">Cancel</button>
        </React.Fragment>
      ) : disabled ? (
        <div className="list-plaque">Shelf disabled — enable to water</div>
      ) : (
        <React.Fragment>
          <HoldBar label={`Hold to water${durMin ? ` · ${durMin} min` : ''}${maintenance ? ' · maintenance' : ''}`} disabled={pending} onFire={onWater}/>
          <div className="list-acts">
            <button className="list-btn q" disabled={pending || !purgeSec} onClick={onPurge} title={purgeSec ? 'Open valve briefly, pump off, to clear trickle-down' : 'Purge is off for this shelf'}>Purge{purgeSec ? ` · ${fmtSecs(purgeSec)}` : ' · off'}</button>
            <button className="list-btn q" disabled={pending} onClick={onDrain} title="Open valve for the full drain-back time, pump off">Drain{drainMin ? ` · ${drainMin} min` : ''}</button>
          </div>
        </React.Fragment>
      )}
      <div className="list-meta">
        last water {s.lastWater}{s.usage && s.usage !== '—' ? ` · ${s.usage}` : ''}
        {s.purgeDue ? <React.Fragment><br/>auto purge {fmtClock(s.purgeDue.at)} · {fmtSecs(s.purgeDue.seconds)}</React.Fragment> : null}
      </div>
      <div className="list-acts low">
        <button className="list-btn q sm" disabled={offline || busy} onClick={() => onSetEnabled(s.zoneKey, disabled)}>{disabled ? 'Enable shelf' : 'Disable shelf'}</button>
        <button className={'list-btn q sm' + (maintenance ? ' ochre' : '')} disabled={offline} onClick={() => onSetMaintenance(!maintenance)}>{maintenance ? 'Exit maintenance' : 'Maintenance'}</button>
      </div>
    </div>
  );
}

// ---- the face -------------------------------------------------------------------
// Shelf actions take the shelf's zone key; onLight and onFan take
// 'on' | 'off' | 'auto'. `rack` is the rack-wide lights, fans and pump.
export function ListFace({ shelves, reservoir, reservoirOnline = true, rackStatus, lockouts = [], clock, day, onWater, onDrain, onPurge, onStop, onShutdown, onLight, onFan, rack, theme, connection = 'online', initialOpen, onThemeToggle, maintenance = false, onSetMaintenance, onSetEnabled, toast = null, onDismissToast, lastSync = '—' }) {
  const [open, setOpen] = React.useState(initialOpen ? { n: initialOpen } : null);
  const current = open ? shelves.find((s) => s.n === open.n) : null;
  const { lightOverride, fanOverride, pumpOn } = rack;
  const wide = !current;
  const power = usePowerDown(onShutdown);
  const [pending, fire] = useOneAtATime();
  const busy = !!(current && isCycling(current.status));
  const offline = connection === 'offline';
  const cycleRunning = rackStatus === RACK.WATERING || rackStatus === RACK.DRAINING;
  const statusText = offline ? 'Controller offline'
    : rackStatus === RACK.LOCKED_OUT ? 'Locked out' + (lockouts.length ? ' · ' + lockoutWords(lockouts) : '')
    : rackStatus + (maintenance && rackStatus !== RACK.MAINTENANCE ? ' · maintenance' : '');
  const statusKey = offline ? SHELF.SENSOR_FAULT : (RACK_CHIP[rackStatus] || SHELF.INACTIVE);
  const pumpKey = pumpOn ? (cycleRunning ? SHELF.WATERING : SHELF.SENSOR_FAULT) : SHELF.INACTIVE;
  const pumpText = pumpOn ? (cycleRunning ? 'Pump · on' : 'Pump · on · no cycle') : 'Pump · off';
  const glassNote = rackStatus === RACK.DRAINING ? 'refilling' : '';
  const key = current ? current.zoneKey : null;

  return (
    <div className={'rack-screen list-face' + (theme === 'light' ? ' light' : '')}>
      <RackFrame/>
      <div className="list-in">
        <div className="list-hd">
          <div className="list-side"><span className="k">Day</span><span className="dt">{day}</span></div>
          <div className="list-mast">
            <div className="list-eye"><span className="list-dia"></span>Dept. of Forestry · Field Station<span className="list-dia" style={{ marginLeft: 7, marginRight: 0 }}></span></div>
            {/* Hold the title 3 s for the power-down popup. */}
            <div className="list-ttl" {...power.hold}>Propagation Unit · No. 01</div>
          </div>
          <div className="list-side r">
            {onThemeToggle && (
              <button className="list-tbtn" onClick={onThemeToggle} aria-label={theme === 'light' ? 'Switch to dark' : 'Switch to limestone'}>
                <ThemeIcon theme={theme} size={16}/>
              </button>
            )}
            <div className="tm"><span className="k">Time</span><span className="dt">{clock}</span></div>
          </div>
        </div>

        {toast && (
          <div className="rack-toast" onClick={onDismissToast} role="status"><span className="d"></span>{toast.text}</div>
        )}

        <div className={'list-scene' + (offline ? ' rk-stale' : '')}>
          <div className="list-left">
            <div className={'list-rows' + (wide ? ' wide' : '')}>
              {shelves.map((s) => <Row key={s.n} s={s} wide={wide} sel={!!(current && current.n === s.n)} onOpen={(sh) => setOpen({ n: sh.n })}/>)}
            </div>
            <div className="list-foot">
              {wide && (
                <React.Fragment>
                  <span className="k">Lights{lightOverride ? ' · manual' : ''}</span>
                  {/* On / Off / Auto, lit by mode, as on the plates face. */}
                  <ModeSwitch as="span" className="list-seg" mode={relayMode(lightOverride)} disabled={offline} onSet={onLight}/>
                  <span className="k">Fans</span>
                  <ModeSwitch as="span" className="list-seg" mode={relayMode(fanOverride)} disabled={offline} onSet={onFan}/>
                </React.Fragment>
              )}
              <Chip status={pumpKey} text={pumpText} style={pumpOn ? {} : { color: 'var(--sdim)', borderColor: 'var(--sline)' }}/>
              <Chip status={statusKey} text={statusText} style={{ marginLeft: 'auto' }}/>
            </div>
          </div>
          {current
            ? <Panel s={current} onClose={() => setOpen(null)} pending={pending} busy={busy}
                onWater={() => fire(onWater, key)} onDrain={() => fire(onDrain, key)} onPurge={() => fire(onPurge, key)}
                onStop={() => fire(onStop, key)} onCancel={() => fire(onStop, key)}
                maintenance={maintenance} onSetMaintenance={onSetMaintenance} onSetEnabled={onSetEnabled} connection={connection} lastSync={lastSync}/>
            : <Glass pct={reservoir} online={reservoirOnline} note={glassNote}/>}
        </div>
      </div>

      <PowerDownPopup power={power} color="#F0E8D4"
        cancelButton={{ className: 'list-btn q sm' }}
        confirmButton={{ className: 'list-btn q sm ochre' }}/>
    </div>
  );
}
