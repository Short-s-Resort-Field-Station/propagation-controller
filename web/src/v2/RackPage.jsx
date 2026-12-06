// The landing "Rack" screen: the day strip and the reservoir sight glass, the
// four switches, one card per shelf with the rack face's dial, and the event
// log. It shows the rack; it does not narrate it. Times and schedules are
// changed in Rack settings only; this page switches things and runs them.
import React from 'react';
import { TANK_L, tankLiters, tankDays, lcdColor } from '../design/vocabulary.js';
import { Dial } from '../design/gauges.jsx';
import { useUnit, gate, Switch, Seg, Lock, useConfirm, hm12, hhmmToH, clockOf, shelfLabel } from './ui.jsx';
import { useRackConfig, todayIn, validHHMM } from './rackdata.js';
import { describeEvent, whenLabel } from './events.js';

const pct = (h) => (h / 24) * 100;
const nowH = () => { const d = new Date(); return d.getHours() + d.getMinutes() / 60; };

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
    `${runs.length} ${runs.length === 1 ? 'soak' : 'soaks'} today`,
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
      <div className="strip-note">{runs.length} {runs.length === 1 ? 'soak' : 'soaks'} today</div>
    </div>
  );
}

// ---- the reservoir sight glass ------------------------------------------------
// The level, the lockout floor drawn at the cutoff, and the estimates.
function Reservoir({ state }) {
  const on = state.reservoirOnline;
  const level = on ? state.reservoir : 0;
  const floor = state.reservoirCutoff;
  const low = on && state.reservoir <= floor;
  return (
    <section className="glass" aria-label="Reservoir">
      <div className="hd"><span className="mono">Reservoir</span><span className="mono dim">{TANK_L} L tank · {Math.round(TANK_L / 3.785)} gal</span></div>
      <div className="body">
        <div className="tube" role="img" aria-label={on ? `Reservoir ${state.reservoir}%, lockout floor ${floor}%` : 'Reservoir level sensor offline'}>
          <i style={{ height: level + '%' }}></i>
          <div className="tk"></div>
          <div className="floor" style={{ bottom: floor + '%' }}></div>
        </div>
        <div className="rd">
          <div className="pc">{on ? state.reservoir : '—'}<span>%</span></div>
          <div className="est">
            {on
              ? <>est. {tankLiters(state.reservoir)} L on hand<br />est. {tankDays(state.reservoir)} days remaining<br />Estimates · uncalibrated flow</>
              : <>level sensor offline<br />no fresh reading<br />check the reservoir probe</>}
          </div>
        </div>
      </div>
      <div className="st">
        <span className={'lvl ' + (!on || low ? 'bad' : 'ok')}><i className="dia"></i>{!on ? 'Sensor offline' : low ? 'Refill required' : 'Level nominal'}</span>
        <span className="mono dim">lockout floor · {floor}%</span>
      </div>
    </section>
  );
}

// "Forced on until 2:05 PM", with what the relay is really doing when the
// two disagree; null when it follows its schedule.
export function forcedText(live, on) {
  if (!live) return null;
  const t = `Forced ${live.mode}${live.until ? ' until ' + clockOf(live.until) : ' until cleared'}`;
  return live.mode === 'on' && !on ? t + ' · relay is off' : live.mode === 'off' && on ? t + ' · relay is on' : t;
}

// ---- one shelf ----------------------------------------------------------------
export function SpeciesLine({ s }) {
  const list = s.speciesList && s.speciesList.length ? s.speciesList : (s.assigned ? [{ name: s.species }] : []);
  if (!list.length) return <div className="pl">Unassigned</div>;
  const two = list.slice(0, 2).map((x) => x.name).join(' + ');
  const more = list.length - 2;
  return <div className="pl">{two}<small>{more > 0 ? `+ ${more} more` : list[0].latin ? <i>{list.map((x) => x.latin).filter(Boolean).slice(0, 2).join(' · ')}</i> : ' '}</small></div>;
}

// The three readings beside the dial, as the old shelf cards named them.
function Readings({ s }) {
  const out = (v, b) => b && v != null && v > 0 && (v < b[0] || v > b[1]);
  return (
    <div className="readings">
      <div><div className="k">Moisture</div><div className="v">{s.probe ? s.moisture : '—'}<small> %VWC</small></div><div className="b">{s.hasRule === false ? 'target · not set' : `target ${s.lo}–${s.hi}`}</div></div>
      <div><div className="k">Root zone temp</div><div className={'v' + (out(s.temp, s.tempBand) ? ' out' : '')}>{s.temp > 0 ? s.temp : '—'}<small> °F</small></div><div className="b">{s.tempBand ? `band ${s.tempBand[0]}–${s.tempBand[1]}` : 'band · not set'}</div></div>
      <div><div className="k">Substrate EC</div><div className={'v' + (out(s.ec, s.ecBand) ? ' out' : '')}>{s.ec != null ? s.ec : '—'}<small> µS/cm</small></div><div className="b">{s.ecBand ? `band ${s.ecBand[0]}–${s.ecBand[1]}` : 'band · not set'}</div></div>
    </div>
  );
}

// What the pump is doing for this shelf right now, in the rack face's words.
function phaseOf(s) {
  if (s.cycle) return `${s.cycle.state} · ${Math.round((s.cycle.duration || 0) / 60)} min`;
  if (s.queued) return `${s.queued.kind} queued${s.queued.behind ? ` · after Shelf ${s.queued.behind}` : ''}`;
  if (s.purgeDue && s.purgeDue.at) return `Auto purge · valve re-opens ${s.purgeDue.seconds} s at ${clockOf(s.purgeDue.at)}`;
  return null;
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
  const act = (label, fn) => async () => { const ok = await fn(s.zoneKey); if (ok) u.say(`${shelfLabel(s.n)}: ${label}.`); };
  const water = () => ask({
    title: `Water ${shelfLabel(s.n)} now`,
    body: `Run a full soak on ${shelfLabel(s.n)}${raw.durMin ? `: ${raw.durMin} min with the pump on, then ${raw.drainMin || 0} min draining back` : ''}? It starts now, even outside the watering window. One shelf waters at a time.` + (state.maintenance ? ' Maintenance mode is on; this still runs.' : ''),
    confirmLabel: 'Water now',
    onConfirm: act('water now sent', actions.water),
  });
  const phase = s.active ? phaseOf(s) : null;
  return (
    <section className="bay" aria-label={shelfLabel(s.n)}>
      <header>
        <span className="no">{s.n}</span>
        <SpeciesLine s={s} />
        <a className="gear" href={`#shelf-${Number(s.n)}`} aria-label={`${shelfLabel(s.n)} settings`}>⚙︎</a>
      </header>
      <span className="statuspill" style={{ '--dot': lcdColor(s.status) }}>{s.status}</span>
      {s.active && (
        <div className="dialrow">
          <Dial value={s.moisture} lo={s.lo} hi={s.hi} active={!!s.probe} hasBand={s.hasRule !== false} size={112} />
          <Readings s={s} />
        </div>
      )}
      {phase && <div className="phase">{phase}</div>}
      {s.active ? (
        <>
          <button type="button" className="big" disabled={!grow.ok || busy} onClick={water}>Water shelf {s.n} now</button>
          <div className="minor">
            <button type="button" disabled={!grow.ok || busy} onClick={act('drain sent', actions.drain)}>Drain</button>
            <button type="button" disabled={!grow.ok || busy || !raw.purgeSec} title={raw.purgeSec ? `Valve open ${raw.purgeSec} s, pump off` : 'Purge is off for this shelf'} onClick={act('purge sent', actions.purge)}>Purge</button>
            <button type="button" className="stop" disabled={!g0.ok || !busy} onClick={act(s.queued && !s.cycle ? 'taken out of the queue' : 'stop sent', actions.stop)}>{s.queued && !s.cycle ? 'Cancel' : 'Stop'}</button>
          </div>
          {!grow.ok && <div className="why">{grow.why}</div>}
          <div className="last">{s.lastWater && s.lastWater !== '—' ? `Last water ${s.lastWaterDate || ''} ${s.lastWater}${s.usage && s.usage !== '—' ? ' · ' + s.usage : ''}` : 'Not watered yet'}</div>
        </>
      ) : s.assigned ? (
        <>
          <p className="note">Readings are ignored and nothing waters it.</p>
          <button type="button" className="btn" disabled={!steward.ok} onClick={() => ask({
            title: `Enable ${shelfLabel(s.n)}`, body: `Turn ${shelfLabel(s.n)} back on? Its probe is read again and it waters by its own rule.`,
            confirmLabel: 'Enable shelf', onConfirm: async () => { const ok = await actions.setShelfEnabled(s.zoneKey, true); if (ok) u.say(`${shelfLabel(s.n)} is enabled.`); },
          })}>Enable shelf</button>
          {!steward.ok && <div className="why">{steward.why}</div>}
        </>
      ) : (
        steward.ok ? <a className="btn" href={`#shelf-${Number(s.n)}`}>Assign specimen</a> : <div className="why">{steward.why}</div>
      )}
      {confirmNode}
    </section>
  );
}

// ---- the four switches ---------------------------------------------------------
// Auto water and Maintenance switch on and off here. Lights and fans are run
// by hand here (on / off / auto); their schedules are set in Rack settings.
function Card({ title, color, on, sub, subHref, forced, children }) {
  return (
    <div className={'sw' + (on ? ' on' : '')} style={{ '--c': color }}>
      <span className="led" aria-hidden="true"></span>
      <div className="t">
        <b>{title}</b>
        {sub != null && (subHref ? <a className="linkish" href={subHref}>{sub}</a> : <span className="hold">{sub}</span>)}
        {forced && <span className="hold forced">{forced}</span>}
      </div>
      {children}
    </div>
  );
}

function Switches({ cfg }) {
  const u = useUnit();
  const { state, actions } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const grow = gate(u.role, u.online, 'Grower');
  const [ask, confirmNode] = useConfirm();
  const auto = state.automation || { enabled: false, window: null };
  const lights = cfg && cfg.lights, fans = cfg && cfg.fans;
  const { lightOn, fanOn, lightOverride, fanOverride } = state.rack;
  const span = (s) => (!s ? 'Not read yet' : s.enabled === false ? 'Schedule off' : validHHMM(s.on_time) ? `${hm12(s.on_time)} – ${hm12(s.off_time)}` : 'Not set');
  const hand = (what, fn) => async (m) => {
    if (await fn(m)) u.say(m === 'auto' ? `${what} back on their schedule.` : `${what} forced ${m} for 2 hours.`);
  };
  const link = (id) => (steward.ok ? '#settings/' + id : null);
  return (
    <>
      <div className="switches">
        <Card title="Auto water" color="var(--water)" on={auto.enabled}
          sub={auto.window ? `${hm12(auto.window.start)} – ${hm12(auto.window.end)}` : 'Any time'} subHref={link('auto')}>
          <Switch label="Automatic watering" checked={auto.enabled} disabled={!steward.ok} color="var(--water)" onChange={(v) => ask(v
            ? { title: 'Start watering automation', body: 'Moisture-triggered soaks will run on every enabled shelf, one shelf at a time, inside the watering window. Make sure every probe is seated in media first.', confirmLabel: 'Start', onConfirm: async () => { if (await actions.setAutomation(true)) u.say('Watering automation on.'); } }
            : { title: 'Stop watering automation', body: 'No soak will fire from the moisture rules until it is switched back on. Lights and fans keep their schedules; manual watering still works.', confirmLabel: 'Stop', danger: true, onConfirm: async () => { if (await actions.setAutomation(false)) u.say('Watering automation off.'); } })} />
        </Card>
        <Card title="Lights" color="var(--sun)" on={lightOn} sub={span(lights)} subHref={link('lights')} forced={forcedText(lightOverride, lightOn)}>
          <Seg label="Lights by hand" value={lightOverride ? lightOverride.mode : 'auto'} disabled={!grow.ok} onChange={hand('Lights', actions.lights)}
            options={[['on', 'on'], ['off', 'off'], ['auto', 'auto']]} />
        </Card>
        <Card title="Fans" color="var(--fan)" on={fanOn} sub={span(fans)} subHref={link('fans')} forced={forcedText(fanOverride, fanOn)}>
          <Seg label="Fans by hand" value={fanOverride ? fanOverride.mode : 'auto'} disabled={!grow.ok} onChange={hand('Fans', actions.fans)}
            options={[['on', 'on'], ['off', 'off'], ['auto', 'auto']]} />
        </Card>
        <Card title="Maintenance" color="var(--warn)" on={state.maintenance} sub={state.maintenance ? 'Automation suspended' : 'Off'}>
          <Switch label="Maintenance mode" checked={state.maintenance} disabled={!steward.ok} color="var(--warn)" onChange={(v) => ask(v
            ? { title: 'Enter maintenance mode', body: 'Suspend irrigation automation across the rack? Pumps won’t fire from moisture triggers while you work. Lighting keeps running and you can still water a shelf by hand.', confirmLabel: 'Enter maintenance', onConfirm: async () => { if (await actions.setMaintenance(true)) u.say('Maintenance mode on.'); } }
            : { title: 'Resume automation', body: 'Resume irrigation automation? Moisture triggers run again on all enabled shelves.', confirmLabel: 'Resume', onConfirm: async () => { if (await actions.setMaintenance(false)) u.say('Maintenance mode off.'); } })} />
        </Card>
      </div>
      {(!steward.ok || !grow.ok) && <Lock why={!grow.ok ? grow.why : steward.why + (u.online ? ' As a Grower you can still run lights and fans by hand.' : '')} />}
      {confirmNode}
    </>
  );
}

// ---- the event log --------------------------------------------------------------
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

  const rackRef = React.useRef(null);
  const [idx, setIdx] = React.useState(0);
  const onScroll = () => { const el = rackRef.current; if (!el) return; const w = el.scrollWidth / Math.max(1, state.shelves.length); setIdx(Math.round(el.scrollLeft / w)); };
  const goto = (i) => { const el = rackRef.current; if (el && el.children[i]) el.children[i].scrollIntoView({ behavior: 'smooth', inline: 'center', block: 'nearest' }); };
  return (
    <>
      <section className="top" aria-label="Today and the reservoir">
        <DayStrip lights={cfg && cfg.lights} fans={cfg && cfg.fans} window={state.automation && state.automation.window} runs={runs} />
        <Reservoir state={state} />
      </section>

      <Switches cfg={cfg} />

      <h2 className="sr">Shelves</h2>
      <div className="rack" ref={rackRef} onScroll={onScroll}>
        {state.shelves.map((s) => <Bay key={s.n} s={s} />)}
      </div>
      <div className="dots" role="group" aria-label="Shelves">
        {state.shelves.map((s, i) => <button key={s.n} type="button" aria-current={i === idx} aria-label={`Show ${shelfLabel(s.n)}`} onClick={() => goto(i)}><span></span></button>)}
      </div>

      <h3 className="sec-h">Event log <a href="#history">Full history ›</a></h3>
      <div className="feed">
        {(state.events || []).slice(0, 8).map((e) => <EventRow key={e.id || e.occurred_at + e.event_type} e={e} />)}
        {!(state.events || []).length && <p className="note">Nothing logged yet.</p>}
      </div>
    </>
  );
}
