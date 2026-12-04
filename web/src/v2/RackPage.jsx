// The landing "Rack" screen (docs/design-handoff/v2/d-home.html): a plain
// sentence about today, the day strip, four big switches, one column per
// shelf, and what the rack did lately.
import React from 'react';
import { PG } from '../design/data.jsx';
import { useUnit, gate, Switch, Modal, Seg, Lock, useConfirm, hm12, hhmmToH, clockOf, shelfLabel } from './ui.jsx';
import { useRackConfig, saveSchedule, saveRackSettings, inSpan, todayIn, validHHMM } from './rackdata.js';
import { describeEvent, whenLabel } from './events.js';

const pct = (h) => (h / 24) * 100;
const nowH = () => { const d = new Date(); return d.getHours() + d.getMinutes() / 60; };

// ---- the sentence ---------------------------------------------------------
export function todayWords({ state, lights, fansOn, window }) {
  const active = state.shelves.filter((s) => s.active);
  const lo = state.lightOverride;
  let a;
  if (lo) a = `Lights held ${lo.mode} by hand${lo.until ? ' until ' + clockOf(lo.until) : ''}.`;
  else if (lights && lights.enabled === false) a = 'The lights schedule is off.';
  else if (lights && !todayIn(lights.days)) a = 'Lights are off today.';
  else if (lights) a = state.shelves[0] && state.shelves[0].light ? `Lights on until ${hm12(lights.off_time)}.` : `Lights off until ${hm12(lights.on_time)}.`;
  else a = '';
  const watering = active.filter((s) => s.status === 'Watering' || s.status === 'Draining');
  const dry = active.filter((s) => s.status === 'Dry');
  const fault = active.filter((s) => s.status === 'Sensor Fault');
  let b;
  if (!active.length) b = 'No shelf is planted yet.';
  else if (watering.length) b = `${shelfLabel(watering[0].n)} is ${watering[0].status === 'Draining' ? 'draining back' : 'watering'} now.`;
  else if (dry.length) b = `${dry.map((s) => shelfLabel(s.n)).join(' and ')} ${dry.length === 1 ? 'is' : 'are'} dry.`;
  else if (fault.length) b = `${shelfLabel(fault[0].n)} has lost its soil probe.`;
  else b = active.every((s) => s.probe) ? 'Every shelf has enough water.' : 'Every reporting shelf has enough water.';
  const head = [a, b].filter(Boolean).join(' ');

  const auto = state.automation || { enabled: false };
  const w = auto.window;
  let p;
  if (state.estop) p = 'The emergency stop is on, so nothing runs until someone resets safety.';
  else if (state.maintenance) p = 'Maintenance mode is on, so automatic watering is paused.';
  else if (!auto.enabled) p = 'Automatic watering is off, so a shelf only waters when someone presses Water now.';
  else if (w && validHHMM(w.start) && validHHMM(w.end)) {
    const open = inSpan(nowH(), hhmmToH(w.start), hhmmToH(w.end));
    const later = hhmmToH(w.start) > nowH();
    p = open ? `The watering window is open until ${hm12(w.end)}.` : `Soaks can start when the watering window opens ${later ? 'at' : 'tomorrow at'} ${hm12(w.start)}.`;
  } else p = 'Shelves water whenever they dry below their mark.';
  const wet = active.filter((s) => s.probe && s.hasRule !== false && s.moisture > s.hi && s.status === 'Healthy');
  return { head, p, wet, fansOn, window };
}

// ---- the day strip ----------------------------------------------------------
function Lane({ label, color, span, ticks = [], off }) {
  const segs = [];
  if (span) {
    const [a, b] = span;
    if (a < b) segs.push([a, b]); else { segs.push([a, 24]); segs.push([0, b]); }
  }
  return (
    <div className={'lane' + (off ? ' off' : '')}>
      <span className="lbl">{label}</span>
      {segs.map(([a, b], i) => <span key={i} className="seg" style={{ left: pct(a) + '%', width: pct(b - a) + '%', background: color }}></span>)}
      {ticks.map((t, i) => <span key={'t' + i} className="tick" style={{ left: pct(t) + '%' }}></span>)}
    </div>
  );
}
function DayStrip({ lights, fans, window, runs }) {
  const span = (s) => (s && validHHMM(s.on_time) && validHHMM(s.off_time) ? [hhmmToH(s.on_time), hhmmToH(s.off_time)] : null);
  const w = window && validHHMM(window.start) && validHHMM(window.end) ? [hhmmToH(window.start), hhmmToH(window.end)] : null;
  const [t, setT] = React.useState(nowH());
  React.useEffect(() => { const id = setInterval(() => setT(nowH()), 60000); return () => clearInterval(id); }, []);
  const lbl = (h) => (h % 24 === 0 ? '12a' : h === 12 ? '12p' : h < 12 ? h + 'a' : (h - 12) + 'p');
  const desc = [
    lights ? `Lights ${lights.enabled === false ? 'schedule off' : hm12(lights.on_time) + ' to ' + hm12(lights.off_time)}` : '',
    fans ? `fans ${fans.enabled === false ? 'schedule off' : hm12(fans.on_time) + ' to ' + hm12(fans.off_time)}` : '',
    w ? `watering window ${hm12(window.start)} to ${hm12(window.end)}` : 'watering any time',
    `${runs.length} ${runs.length === 1 ? 'soak' : 'soaks'} so far today`,
  ].filter(Boolean).join(', ');
  return (
    <div className="strip" role="img" aria-label={'Today: ' + desc}>
      <div className="lanes">
        <Lane label="Lights" color="var(--sun)" span={span(lights)} off={lights && (lights.enabled === false || !todayIn(lights.days))} />
        <Lane label="Fans" color="var(--fan)" span={span(fans)} off={fans && (fans.enabled === false || !todayIn(fans.days))} />
        <Lane label="Water" color="color-mix(in srgb, var(--water) 30%, transparent)" span={w || [0, 24]} ticks={runs} />
        <span className="nowline" style={{ left: pct(t) + '%' }}></span>
      </div>
      <div className="hours" aria-hidden="true">{[0, 3, 6, 9, 12, 15, 18, 21, 24].map((h) => <span key={h} style={{ left: pct(h) + '%' }}>{lbl(h)}</span>)}</div>
      <div className="strip-note">{runs.length ? `${runs.length} ${runs.length === 1 ? 'soak' : 'soaks'} today, each tick is one.` : 'No soaks yet today.'}</div>
    </div>
  );
}

// ---- small dialogs for the switches -----------------------------------------
function TimesDialog({ title, hint, start, end, allowBlank, onSave, onClose }) {
  const [a, setA] = React.useState(start || '');
  const [b, setB] = React.useState(end || '');
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const blank = !a && !b;
  const ok = (allowBlank && blank) || (validHHMM(a) && validHHMM(b) && a !== b);
  const save = async () => {
    setBusy(true); setErr('');
    try { await onSave(blank ? null : { start: a, end: b }); onClose(); }
    catch (e) { setErr((e && e.message) || 'Could not save.'); setBusy(false); }
  };
  return (
    <Modal title={title} onClose={onClose}>
      {hint && <p>{hint}</p>}
      <div className="grid2" style={{ marginTop: 10 }}>
        <label className="field"><span>From</span><input type="time" value={a} onChange={(e) => setA(e.target.value)} data-autofocus /></label>
        <label className="field"><span>To</span><input type="time" value={b} onChange={(e) => setB(e.target.value)} /></label>
      </div>
      {!ok && !blank && <p className="err" style={{ marginTop: 8 }}>Set both times, and make them different.</p>}
      {err && <p className="err" role="alert" style={{ marginTop: 8 }}>{err}</p>}
      <div className="btn-row">
        {allowBlank && <button type="button" className="btn" onClick={() => { setA(''); setB(''); }}>Any time</button>}
        <button type="button" className="btn" onClick={onClose}>Cancel</button>
        <button type="button" className="btn primary" disabled={!ok || busy} onClick={save}>{busy ? 'Saving…' : 'Save'}</button>
      </div>
    </Modal>
  );
}

export function overrideText(live, on) {
  if (!live) return on ? 'On now' : 'Off now';
  const t = `Held ${live.mode} by hand${live.until ? ' until ' + clockOf(live.until) : ' until set back'}`;
  return live.mode === 'on' && !on ? t + ' · relay is off' : live.mode === 'off' && on ? t + ' · relay is on' : t;
}

export function HandDialog({ what, override, on, onSet, onClose }) {
  const cur = override ? override.mode : 'auto';
  const [busy, setBusy] = React.useState(false);
  const set = async (m) => { setBusy(true); const ok = await onSet(m); setBusy(false); if (ok) onClose(); };
  return (
    <Modal title={`${what} by hand`} onClose={onClose}>
      <p>{overrideText(override, on)}. On or Off holds for 2 hours, then the schedule takes back over. Schedule lets go now.</p>
      <div className="btn-row" style={{ justifyContent: 'flex-start' }}>
        <Seg label={`${what} by hand`} value={cur} disabled={busy} onChange={set} options={[['on', 'On'], ['off', 'Off'], ['auto', 'Schedule']]} />
      </div>
      <div className="btn-row"><button type="button" className="btn" onClick={onClose}>Close</button></div>
    </Modal>
  );
}

// Long press (or right click) on a switch opens its hand control.
function useLongPress(fn) {
  const t = React.useRef(0);
  const fired = React.useRef(false);
  const start = () => { fired.current = false; clearTimeout(t.current); t.current = setTimeout(() => { fired.current = true; fn(); }, 600); };
  const stop = () => clearTimeout(t.current);
  return {
    onPointerDown: start, onPointerUp: stop, onPointerLeave: stop, onPointerCancel: stop,
    onContextMenu: (e) => { e.preventDefault(); stop(); fn(); },
    onClickCapture: (e) => { if (fired.current) { e.preventDefault(); e.stopPropagation(); fired.current = false; } },
  };
}

// ---- one shelf ----------------------------------------------------------------
const STATUS_DOT = { Healthy: 'var(--ok)', Monitoring: 'var(--sun)', Dry: 'var(--warn)', Watering: 'var(--water)', Draining: 'var(--water)',
  Queued: 'var(--water)', 'Sensor Fault': 'var(--warn)', Disabled: 'var(--faint)', Inactive: 'var(--faint)', Maintenance: 'var(--sun)' };
const STATUS_WORD = { Healthy: 'Healthy', Monitoring: 'Drying', Dry: 'Dry', Watering: 'Watering', Draining: 'Draining', Queued: 'Queued',
  'Sensor Fault': 'Probe offline', Disabled: 'Paused', Inactive: 'Empty', Maintenance: 'Maintenance' };

export function verdictFor(s, state) {
  const auto = state.automation || {};
  const raw = s.raw || {};
  const purge = s.purgeDue && s.purgeDue.at ? ` Tray purge due at ${clockOf(s.purgeDue.at)}.` : '';
  switch (s.status) {
    case 'Watering': return ['water', `Watering now: the pump runs ${s.cycle && s.cycle.duration ? Math.round(s.cycle.duration / 60) + ' min' : 'for the soak'}, then the tray drains back.`];
    case 'Draining': return ['water', 'Draining back to the reservoir.' + purge];
    case 'Queued': return ['water', s.queued ? `Queued to ${s.queued.kind.toLowerCase()} after ${s.queued.behind ? shelfLabel(s.queued.behind) : 'the shelf ahead'}.` : 'Waiting its turn for the pump.'];
    case 'Sensor Fault': return ['bad', 'The soil probe is not reporting. ' + (raw.offlineBehavior === 'ignore' ? 'It keeps to its schedule anyway.' : 'Automatic watering is locked out for this shelf until it is back.')];
    case 'Maintenance': return ['warn', 'Maintenance mode: probe alarms are quiet while you work.' + purge];
    case 'Dry': return ['bad', `Dry: ${s.moisture}% is under the ${s.lo}% mark. ` + (raw.ruleEnabled === false ? 'Automatic watering is off for this shelf; press Water now.'
      : !auto.enabled || state.maintenance ? 'Automatic watering is off; press Water now.' : 'It waters at the next chance in the watering window.')];
    case 'Monitoring': return ['warn', `Drying: ${s.moisture}%, close to the ${s.lo}% mark.` + purge];
    default:
      if (s.hasRule === false) return ['idle', 'No watering mark set yet. Set one in its settings.'];
      if (!s.probe) return ['idle', 'No probe reading right now.'];
      if (s.moisture > s.hi) return ['water', `A little wet. It won't water until it dries under ${s.lo}%.` + purge];
      return ['ok', `Comfortable. Next soak when it drops under ${s.lo}%.` + purge];
  }
}

function Readings({ s }) {
  const out = (v, b) => b && v != null && v > 0 && (v < b[0] || v > b[1]);
  return (
    <div className="readings">
      <div><div className="k">Soil moisture</div><div className="v">{s.probe ? s.moisture + '%' : '–'} <small>{s.hasRule === false ? 'no target' : `target ${s.lo}–${s.hi}`}</small></div></div>
      <div><div className="k">Roots</div><div className={'v' + (out(s.temp, s.tempBand) ? ' out' : '')}>{s.temp > 0 ? s.temp + '°F' : '–'} <small>{s.tempBand ? `${s.tempBand[0]}–${s.tempBand[1]}` : 'no range'}</small></div></div>
      <div><div className="k">Salts (EC)</div><div className={'v' + (out(s.ec, s.ecBand) ? ' out' : '')}>{s.ec != null ? s.ec : '–'} <small>µS/cm{s.ecBand ? ` · ${s.ecBand[0]}–${s.ecBand[1]}` : ''}</small></div></div>
    </div>
  );
}

export function Tank({ s, small }) {
  const max = Math.max(40, Math.ceil((Math.max(s.hi || 0, s.moisture || 0) * 1.25) / 10) * 10);
  const sc = (v) => Math.max(0, Math.min(100, (v / max) * 100));
  const label = s.probe ? `Soil moisture ${s.moisture}%` + (s.hasRule === false ? ', no target set' : `, target ${s.lo} to ${s.hi}`) : 'Soil moisture: no reading';
  return (
    <div className={'tank' + (small ? ' small' : '')} role="img" aria-label={label}>
      {s.hasRule !== false && <span className="band" style={{ bottom: sc(s.lo) + '%', height: Math.max(2, sc(s.hi) - sc(s.lo)) + '%' }}></span>}
      {s.probe && <span className="fill" style={{ height: sc(s.moisture) + '%' }}></span>}
      {!small && <span className="val">{s.probe ? s.moisture + '%' : '–'}</span>}
    </div>
  );
}

export function SpeciesLine({ s }) {
  const list = s.speciesList && s.speciesList.length ? s.speciesList : (s.assigned ? [{ name: s.species }] : []);
  if (!list.length) return <div className="pl">Empty bay<small>Nothing planted</small></div>;
  const two = list.slice(0, 2).map((x) => x.name).join(' + ');
  const more = list.length - 2;
  return <div className="pl">{two}<small>{more > 0 ? `+ ${more} more` : list[0].latin ? <i>{list.map((x) => x.latin).filter(Boolean).slice(0, 2).join(' · ')}</i> : ' '}</small></div>;
}

function Bay({ s }) {
  const u = useUnit();
  const { state, actions } = u;
  const g0 = gate(u.role, u.online, 'Grower');
  // An emergency stop holds every output off; starting water would be refused.
  const grow = g0.ok && state.estop ? { ok: false, why: 'The emergency stop is on. Reset safety first.' } : g0;
  const steward = gate(u.role, u.online, 'Steward');
  const [ask, confirmNode] = useConfirm();
  const busy = !!s.cycle || !!s.queued;
  const raw = s.raw || {};
  const act = (label, fn) => async () => { const ok = await fn(s); if (ok) u.say(`${shelfLabel(s.n)}: ${label}. The controller accepted it.`); };
  const water = () => ask({
    title: `Water ${shelfLabel(s.n)} now`,
    body: `Run a full soak on ${shelfLabel(s.n)}${raw.durMin ? `: ${raw.durMin} min with the pump on, then ${raw.drainMin || 0} min draining back` : ''}? It starts now, even outside the watering window. One shelf waters at a time.` + (state.maintenance ? ' Maintenance mode is on; this still runs.' : ''),
    confirmLabel: 'Water now',
    onConfirm: act('water now sent', actions.water),
  });
  const [kind, text] = s.active ? verdictFor(s, state) : s.assigned ? ['idle', 'Paused. Its probe is ignored and nothing waters it.'] : ['idle', 'Empty bay. Assign plants to bring it online.'];
  return (
    <section className="bay" aria-label={shelfLabel(s.n)}>
      <header>
        <span className="no">{s.n}</span>
        <SpeciesLine s={s} />
        <a className="gear" href={`#shelf-${Number(s.n)}`} aria-label={`${shelfLabel(s.n)} settings`}>⚙︎</a>
      </header>
      <span className="statuspill" style={{ '--dot': STATUS_DOT[s.status] || 'var(--ok)' }}>{STATUS_WORD[s.status] || s.status}</span>
      {s.active && <div className="tankrow"><Tank s={s} /><Readings s={s} /></div>}
      <div className={'verdict ' + kind}>{text}</div>
      {s.active ? (
        <>
          <button type="button" className="big" disabled={!grow.ok || busy} onClick={water}>Water shelf {s.n} now</button>
          <div className="minor">
            <button type="button" disabled={!grow.ok || busy} onClick={act('drain sent', actions.drain)}>Drain</button>
            <button type="button" disabled={!grow.ok || busy || !raw.purgeSec} title={raw.purgeSec ? `Valve open ${raw.purgeSec} s, pump off` : 'Purge is off for this shelf'} onClick={act('purge sent', actions.purge)}>Purge</button>
            <button type="button" className="stop" disabled={!g0.ok || !busy} onClick={act(s.queued && !s.cycle ? 'taken out of the queue' : 'stop sent', actions.stop)}>{s.queued && !s.cycle ? 'Cancel' : 'Stop'}</button>
          </div>
          {!grow.ok ? <div className="why">{grow.why}</div> : !raw.purgeSec ? <div className="why">Purge is off for this shelf. Set a purge time in its settings.</div> : null}
          <div className="last">{s.lastWater && s.lastWater !== '—' ? `Last watered ${s.lastWaterDate || ''} ${s.lastWater}${s.usage && s.usage !== '—' ? ' · ' + s.usage + ' soak' : ''}` : 'Not watered yet'}</div>
        </>
      ) : s.assigned ? (
        <>
          <button type="button" className="btn" disabled={!steward.ok} onClick={() => ask({
            title: `Turn ${shelfLabel(s.n)} back on`, body: `Turn ${shelfLabel(s.n)} back on? Its probe is read again and it waters by its own rule.`,
            confirmLabel: 'Turn back on', onConfirm: async () => { const ok = await actions.setShelfEnabled(s.n, true); if (ok) u.say(`${shelfLabel(s.n)} is back on. The controller confirmed it.`); },
          })}>Turn back on</button>
          {!steward.ok && <div className="why">{steward.why}</div>}
        </>
      ) : (
        steward.ok ? <a className="btn" href={`#shelf-${Number(s.n)}`}>Assign plants</a> : <div className="why">{steward.why}</div>
      )}
      {confirmNode}
    </section>
  );
}

// ---- the four switches ---------------------------------------------------------
function SwitchCard({ title, color, on, checked, onToggle, can, time, onTime, timeLabel, hold, holdForced, onHand, handLabel, canHand }) {
  const lp = useLongPress(() => { if (onHand && canHand) onHand(); });
  return (
    <div className={'sw' + (on ? ' on' : '')} style={{ '--c': color }}>
      <span className="led" aria-hidden="true"></span>
      <div className="t">
        <b>{title}</b>
        {time != null && <button type="button" className="linkish" disabled={!onTime} onClick={onTime} aria-label={`${timeLabel}, now ${time}`}>{time}</button>}
        {(hold || onHand) && <span className="holdrow">{hold && <span className={'hold' + (holdForced ? ' forced' : '')}>{hold}</span>}
          {onHand && canHand && <button type="button" className="handbtn" onClick={onHand} aria-label={handLabel}>by hand</button>}</span>}
      </div>
      <span {...lp}><Switch checked={checked} onChange={onToggle} disabled={!can} label={title} color={color} title={onHand ? 'Long-press for hand control' : undefined} /></span>
    </div>
  );
}

function Switches({ cfg, reload }) {
  const u = useUnit();
  const { state, actions, svc } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const grow = gate(u.role, u.online, 'Grower');
  const [ask, confirmNode] = useConfirm();
  const [dlg, setDlg] = React.useState(null);
  const auto = state.automation || { enabled: false, window: null };
  const lights = cfg && cfg.lights, fans = cfg && cfg.fans;
  const lightOn = !!(state.shelves[0] && state.shelves[0].light);
  const span = (s) => (s && validHHMM(s.on_time) ? `${hm12(s.on_time)} – ${hm12(s.off_time)}` : 'Not set');
  const toggleSched = (which, label, cur) => async (v) => {
    try { await saveSchedule(svc, which, { enabled: v }); await reload(); u.say(`${label} schedule ${v ? 'on' : 'off'}. The controller saved it.`); }
    catch (e) { u.say(`${label}: ${e.message}`); }
  };
  return (
    <>
      <div className="switches">
        <SwitchCard title="Auto water" color="var(--water)" on={auto.enabled} checked={auto.enabled} can={steward.ok}
          onToggle={(v) => ask(v
            ? { title: 'Start automatic watering', body: 'Soaks will start by themselves on every shelf that is on, one shelf at a time, inside the watering window. Make sure every probe is in the soil first.', confirmLabel: 'Start', onConfirm: async () => { if (await actions.setAutomation(true)) u.say('Automatic watering is on. The controller confirmed it.'); } }
            : { title: 'Stop automatic watering', body: 'No soak will start by itself until this is switched back on. Lights and fans keep their schedules; Water now still works.', confirmLabel: 'Stop', danger: true, onConfirm: async () => { if (await actions.setAutomation(false)) u.say('Automatic watering is off. The controller confirmed it.'); } })}
          time={auto.window ? `${hm12(auto.window.start)} – ${hm12(auto.window.end)}` : 'Any time'} timeLabel="Change the watering window"
          onTime={steward.ok ? () => setDlg('window') : null} hold={auto.enabled ? null : 'Only Water now waters'} />
        <SwitchCard title="Lights" color="var(--sun)" on={lightOn} checked={!lights || lights.enabled !== false} can={steward.ok && !!lights}
          onToggle={toggleSched('lights', 'Lights')} time={span(lights)} timeLabel="Change the lights schedule"
          onTime={steward.ok && lights ? () => setDlg('lights') : null}
          hold={overrideText(state.lightOverride, lightOn)} holdForced={!!state.lightOverride}
          onHand={() => setDlg('hand-lights')} canHand={grow.ok} handLabel="Lights by hand" />
        <SwitchCard title="Fans" color="var(--fan)" on={state.fanOn} checked={!fans || fans.enabled !== false} can={steward.ok && !!fans}
          onToggle={toggleSched('fans', 'Fans')} time={span(fans)} timeLabel="Change the fans schedule"
          onTime={steward.ok && fans ? () => setDlg('fans') : null}
          hold={overrideText(state.fanOverride, state.fanOn)} holdForced={!!state.fanOverride}
          onHand={() => setDlg('hand-fans')} canHand={grow.ok} handLabel="Fans by hand" />
        <SwitchCard title="Maintenance" color="var(--warn)" on={state.maintenance} checked={state.maintenance} can={steward.ok}
          onToggle={(v) => ask(v
            ? { title: 'Turn on maintenance mode', body: 'Pause automatic watering across the rack while you work? Nothing waters by itself. Lights and fans keep running, and you can still water a shelf by hand.', confirmLabel: 'Turn on maintenance', onConfirm: async () => { if (await actions.setMaintenance(true)) u.say('Maintenance mode is on. The controller confirmed it.'); } }
            : { title: 'Leave maintenance mode', body: 'Resume automatic watering? Shelves water by their own rules again on every shelf that is on.', confirmLabel: 'Resume', onConfirm: async () => { if (await actions.setMaintenance(false)) u.say('Maintenance mode is off. The controller confirmed it.'); } })}
          hold="Pauses all watering" />
      </div>
      {(!steward.ok || !grow.ok) && <Lock why={!grow.ok ? grow.why : steward.why + (u.online ? ' As a Grower you can still switch lights and fans by hand.' : '')} />}
      {dlg === 'window' && <TimesDialog title="Watering window" hint="Soaks may start only inside this window. Pick Any time to allow soaks all day."
        start={auto.window && auto.window.start} end={auto.window && auto.window.end} allowBlank
        onSave={async (w) => { await saveRackSettings(svc, { window: w }); await actions.refresh(); await reload(); u.say('Watering window saved.'); }} onClose={() => setDlg(null)} />}
      {(dlg === 'lights' || dlg === 'fans') && <TimesDialog title={dlg === 'lights' ? 'Lights schedule' : 'Fans schedule'} hint="On and off times. They can run past midnight."
        start={(dlg === 'lights' ? lights : fans).on_time} end={(dlg === 'lights' ? lights : fans).off_time}
        onSave={async (w) => { await saveSchedule(svc, dlg, { on_time: w.start, off_time: w.end }); await reload(); await actions.refresh(); u.say(`${dlg === 'lights' ? 'Lights' : 'Fans'} schedule saved.`); }} onClose={() => setDlg(null)} />}
      {dlg === 'hand-lights' && <HandDialog what="Lights" override={state.lightOverride} on={lightOn} onClose={() => setDlg(null)}
        onSet={(m) => actions.lights(m === 'auto' ? 'auto' : m === 'on', { expiresMinutes: 120 })} />}
      {dlg === 'hand-fans' && <HandDialog what="Fans" override={state.fanOverride} on={state.fanOn} onClose={() => setDlg(null)}
        onSet={(m) => actions.fans(m === 'auto' ? 'auto' : m === 'on', { expiresMinutes: 120 })} />}
      {confirmNode}
    </>
  );
}

// ---- the feed -------------------------------------------------------------------
export function EventRow({ e, Tag = 'div' }) {
  const [open, setOpen] = React.useState(false);
  const d = describeEvent(e);
  return (
    <Tag className={'ev ' + d.tone}>
      <i aria-hidden="true"></i>
      <div className="body">
        <time dateTime={e.occurred_at}>{whenLabel(e.occurred_at)}</time>
        {d.text} <button type="button" className="more" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'hide details' : 'details'}</button>
        {open && <div className="raw">{e.message}<br />{e.event_type}{e.actor ? ' · ' + e.actor : ''} · {e.level}</div>}
      </div>
    </Tag>
  );
}

// ---- page -------------------------------------------------------------------------
export function RackPage() {
  const u = useUnit();
  const { state, svc } = u;
  const [cfg, reload] = useRackConfig(svc);
  const [runs, setRuns] = React.useState([]);
  const lastLog = (state.events || [])[0];
  React.useEffect(() => {
    let alive = true;
    const day0 = new Date(); day0.setHours(0, 0, 0, 0);
    svc.cycles(60).then((r) => {
      if (!alive) return;
      setRuns((r.cycles || []).filter((c) => {
        const t = new Date(c.started_at).getTime();
        const ran = c.actual_duration_seconds > 0 || (c.result === 'running' && c.trigger_source !== 'drain' && c.trigger_source !== 'purge');
        return t >= day0.getTime() && ran && c.result !== 'locked_out';
      }).map((c) => { const d = new Date(c.started_at); return d.getHours() + d.getMinutes() / 60; }));
    }).catch(() => {});
    return () => { alive = false; };
  }, [svc, lastLog && lastLog.id]);
  React.useEffect(() => { const t = setInterval(reload, 60000); return () => clearInterval(t); }, [reload]);

  const words = todayWords({ state, lights: cfg && cfg.lights, fansOn: state.fanOn, window: state.automation && state.automation.window });
  const rackRef = React.useRef(null);
  const [idx, setIdx] = React.useState(0);
  const onScroll = () => { const el = rackRef.current; if (!el) return; const w = el.scrollWidth / Math.max(1, state.shelves.length); setIdx(Math.round(el.scrollLeft / w)); };
  const goto = (i) => { const el = rackRef.current; if (el && el.children[i]) el.children[i].scrollIntoView({ behavior: 'smooth', inline: 'center', block: 'nearest' }); };
  const alertsN = u.alerts.open.length + u.alerts.camera.filter((a) => !a.acked_at).length;
  const floor = state.reservoirFloor || 20;
  const STATUS_WORDS = { Operational: 'running normally', Watering: 'watering', Draining: 'draining back', Maintenance: 'maintenance', 'Locked Out': 'locked out', Fault: 'needs attention' };
  return (
    <>
      <section className="today" aria-label="Today">
        <div>
          <div className="mono kick">Today · {u.online ? STATUS_WORDS[state.rackStatus] || state.rackStatus : 'out of reach'}</div>
          <h2>{words.head}</h2>
          <p>{words.p}{words.wet.length ? <> <em>{words.wet.map((s) => shelfLabel(s.n)).join(' and ')} {words.wet.length === 1 ? 'is' : 'are'} a little wet</em> and will sit out until {words.wet.length === 1 ? 'it dries' : 'they dry'}.</> : null}</p>
          <div className="facts">
            {state.reservoirOnline
              ? <span className={state.reservoir <= floor ? 'bad' : ''}>Reservoir <b>{state.reservoir}%</b> · about {PG.tankDays(state.reservoir)} {PG.tankDays(state.reservoir) === 1 ? 'day' : 'days'}</span>
              : <span className="bad">Reservoir <b>sensor offline</b></span>}
            <span>Pump stops under <b>{floor}%</b></span>
            <span>Pump <b>{state.pumpOn ? 'running' : 'resting'}</b></span>
            <span>Alerts <b>{alertsN ? alertsN : 'none'}</b></span>
          </div>
        </div>
        <DayStrip lights={cfg && cfg.lights} fans={cfg && cfg.fans} window={state.automation && state.automation.window} runs={runs} />
      </section>

      <Switches cfg={cfg} reload={reload} />

      <h2 className="sr">Shelves</h2>
      <div className="rack" ref={rackRef} onScroll={onScroll}>
        {state.shelves.map((s) => <Bay key={s.n} s={s} />)}
      </div>
      <div className="dots" role="group" aria-label="Shelves">
        {state.shelves.map((s, i) => <button key={s.n} type="button" aria-current={i === idx} aria-label={`Show ${shelfLabel(s.n)}`} onClick={() => goto(i)}><span></span></button>)}
      </div>

      <h3 className="sec-h">What the rack did <a href="#history">Full history</a></h3>
      <div className="feed">
        {(state.events || []).slice(0, 8).map((e) => <EventRow key={e.id || e.occurred_at + e.event_type} e={e} />)}
        {!(state.events || []).length && <p className="note">Nothing logged yet.</p>}
      </div>
    </>
  );
}
