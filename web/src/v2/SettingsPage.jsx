// Rack settings (docs/design-handoff/v2/f-rack.html): everything that applies
// to the whole rack, each section tagged with the role that can change it.
import React from 'react';
import { PUSH_CATEGORIES } from '../live/push-ui.jsx';
import { useUnit, gate, Switch, Num, Seg, Sec, F, Lock, Modal, useConfirm, clockOf, dayClock } from './ui.jsx';
import { useRackConfig, saveSchedule, saveRackSettings, DAYS, TIMEZONES, validHHMM } from './rackdata.js';
import { overrideText } from './RackPage.jsx';
import { lockoutWords } from './events.js';
import { CameraSettingsSection } from './CamerasPage.jsx';

const SECTIONS = [
  ['auto', 'Automatic watering', 'Steward'], ['lights', 'Lights', 'Steward'], ['fans', 'Fans', 'Steward'],
  ['safety', 'Safety', 'Grower+'], ['notify', 'Notifications', 'This device'], ['cams', 'Cameras', 'Steward'],
  ['people', 'People', 'Steward'], ['box', 'Control box', 'Signed in'],
];
const CHIP = { auto: 'Watering', notify: 'Notifications', cams: 'Cameras', box: 'Control box' };

function SaveRow({ dirty, ok, busy, msg, onSave, onDiscard, can, label = 'Save' }) {
  return (
    <div className="btn-row">
      <button type="button" className="btn primary" disabled={!can || !dirty || !ok || busy} onClick={onSave}>{busy ? 'Saving…' : label}</button>
      {dirty && <button type="button" className="btn" disabled={busy} onClick={onDiscard}>Discard</button>}
      {msg && <span className={msg.ok ? 'okmsg' : 'err'} role="status">{msg.text}</span>}
    </div>
  );
}

// ---- automatic watering --------------------------------------------------------
function AutoSection({ cfg, reload }) {
  const u = useUnit();
  const { state, actions, svc } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const [ask, confirmNode] = useConfirm();
  const base = React.useMemo(() => {
    const w = state.automation && state.automation.window;
    const safety = cfg && cfg.settings && cfg.settings.safety;
    return { start: w ? w.start : '', end: w ? w.end : '', minReservoir: safety && safety.min_reservoir_level != null ? safety.min_reservoir_level : (state.reservoirFloor || 20) };
  }, [state.automation, cfg, state.reservoirFloor]);
  const [v, setV] = React.useState(base);
  const [dirty, setDirty] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [msg, setMsg] = React.useState(null);
  React.useEffect(() => { if (!dirty) setV(base); }, [base]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k) => (x) => { setV((p) => ({ ...p, [k]: x })); setDirty(true); setMsg(null); };
  const hasWin = !!(v.start || v.end);
  const winOk = !hasWin || (validHHMM(v.start) && validHHMM(v.end) && v.start !== v.end);
  const ok = winOk && v.minReservoir >= 5 && v.minReservoir <= 60;
  const save = async () => {
    setBusy(true); setMsg(null);
    try {
      await saveRackSettings(svc, { window: hasWin ? { start: v.start, end: v.end } : null, minReservoir: v.minReservoir });
      setDirty(false); await actions.refresh(); await reload();
      setMsg({ ok: true, text: 'Saved. The controller confirmed it.' });
    } catch (e) { setMsg({ ok: false, text: (e && e.message) || 'Could not save.' }); }
    setBusy(false);
  };
  const auto = state.automation || {};
  return (
    <Sec id="auto" title="Automatic watering" tag="Steward" intro="One shelf waters at a time. The pump runs for the whole soak, then the tray drains back. Each shelf's targets live in its own settings.">
      <Lock why={steward.why} />
      <F first label="Automatic watering" hint={auto.enabled ? 'On: shelves water by themselves when they dry out.' : 'Off: shelves only water when someone presses Water now.'}>
        <Switch label="Automatic watering" checked={!!auto.enabled} disabled={!steward.ok} onChange={(on) => ask(on
          ? { title: 'Start automatic watering', confirmLabel: 'Start', body: 'Soaks will start by themselves on every shelf that is on, one shelf at a time, inside the watering window. Make sure every probe is in the soil first.', onConfirm: async () => { if (await actions.setAutomation(true)) u.say('Automatic watering is on. The controller confirmed it.'); } }
          : { title: 'Stop automatic watering', confirmLabel: 'Stop', danger: true, body: 'No soak will start by itself until this is switched back on. Lights and fans keep their schedules; Water now still works.', onConfirm: async () => { if (await actions.setAutomation(false)) u.say('Automatic watering is off. The controller confirmed it.'); } })} />
      </F>
      <F label="Watering window" hint="Soaks may start only in this window. Clear both times to allow any time.">
        <input className="time-in" type="time" aria-label="Watering window opens" value={v.start} disabled={!steward.ok} onChange={(e) => set('start')(e.target.value)} /> to
        <input className="time-in" type="time" aria-label="Watering window closes" value={v.end} disabled={!steward.ok} onChange={(e) => set('end')(e.target.value)} />
        {hasWin && <button type="button" className="btn small" disabled={!steward.ok} onClick={() => { set('start')(''); set('end')(''); }}>Any time</button>}
      </F>
      {!winOk && <p className="err">Set both times, and make them different, or clear both.</p>}
      <F label="Reservoir cutoff" hint={`The pump locks out below this level. Now ${state.reservoirOnline ? state.reservoir + '%' : 'unknown (sensor offline)'}.`}>
        <Num label="Reservoir cutoff, percent" value={v.minReservoir} onChange={set('minReservoir')} min={5} max={60} unit="%" disabled={!steward.ok} />
      </F>
      <SaveRow can={steward.ok} dirty={dirty} ok={ok} busy={busy} msg={msg} onSave={save} onDiscard={() => { setV(base); setDirty(false); }} />
      {confirmNode}
    </Sec>
  );
}

// ---- lights and fans -------------------------------------------------------------
function ScheduleSection({ which, cfg, reload }) {
  const u = useUnit();
  const { state, actions, svc } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const grow = gate(u.role, u.online, 'Grower');
  const what = which === 'lights' ? 'Lights' : 'Fans';
  const sch = cfg && cfg[which];
  const base = React.useMemo(() => (sch ? { enabled: !!sch.enabled, on: sch.on_time || '', off: sch.off_time || '', days: sch.days && sch.days.length ? sch.days.map((d) => String(d).toLowerCase()) : DAYS.map((d) => d[0]), tz: sch.timezone || 'America/Chicago' } : null), [sch]);
  const [v, setV] = React.useState(base);
  const [dirty, setDirty] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [msg, setMsg] = React.useState(null);
  React.useEffect(() => { if (!dirty) setV(base); }, [base]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k) => (x) => { setV((p) => ({ ...p, [k]: x })); setDirty(true); setMsg(null); };
  const on = which === 'lights' ? !!(state.shelves[0] && state.shelves[0].light) : state.fanOn;
  const override = which === 'lights' ? state.lightOverride : state.fanOverride;
  const hand = async (m) => {
    const fn = which === 'lights' ? actions.lights : actions.fans;
    const done = await fn(m === 'auto' ? 'auto' : m === 'on', { expiresMinutes: 120 });
    if (done) u.say(m === 'auto' ? `${what} are back on their schedule. The controller confirmed it.` : `${what} held ${m} for 2 hours. The controller confirmed it.`);
  };
  const id = which;
  if (!v) {
    return (
      <Sec id={id} title={which === 'lights' ? 'Lights' : 'Circulation fans'} tag="Steward · by hand Grower+">
        <p className="note">{cfg ? `No ${what.toLowerCase()} schedule is set on the controller.` : 'Reading the schedule…'}</p>
      </Sec>
    );
  }
  // The form keeps the days spelled out; all seven are sent as [] (daily).
  const daysOn = v.days;
  const toggleDay = (k) => set('days')(DAYS.map((d) => d[0]).filter((d) => (d === k ? !daysOn.includes(k) : daysOn.includes(d))));
  const noDays = daysOn.length === 0;
  const ok = validHHMM(v.on) && validHHMM(v.off) && v.on !== v.off && !noDays;
  const tzs = TIMEZONES.some((t) => t[0] === v.tz) ? TIMEZONES : [[v.tz, v.tz]].concat(TIMEZONES);
  const save = async () => {
    setBusy(true); setMsg(null);
    try {
      await saveSchedule(svc, which, { enabled: v.enabled, on_time: v.on, off_time: v.off, days: v.days.length === 7 ? [] : v.days, timezone: v.tz });
      setDirty(false); await reload(); await actions.refresh();
      setMsg({ ok: true, text: 'Saved. The controller confirmed it.' });
    } catch (e) { setMsg({ ok: false, text: (e && e.message) || 'Could not save.' }); }
    setBusy(false);
  };
  return (
    <Sec id={id} title={which === 'lights' ? 'Lights' : 'Circulation fans'} tag="Steward · by hand Grower+">
      <Lock why={steward.why && grow.ok ? steward.why + ' You can still switch them by hand.' : steward.why} />
      <F first label={`${what} schedule`} hint={<span className="state">{v.enabled ? 'Following the schedule' : 'Schedule off: they only move by hand'} · <b className={override ? 'forced' : ''}>{overrideText(override, on).toLowerCase()}</b></span>}>
        <Switch label={`${what} schedule`} checked={v.enabled} onChange={set('enabled')} disabled={!steward.ok} />
      </F>
      <F label="On and off" hint={v.on && v.off && v.off < v.on ? 'Runs past midnight.' : 'Can run past midnight.'}>
        <input className="time-in" type="time" aria-label={`${what} on at`} value={v.on} disabled={!steward.ok} onChange={(e) => set('on')(e.target.value)} /> to
        <input className="time-in" type="time" aria-label={`${what} off at`} value={v.off} disabled={!steward.ok} onChange={(e) => set('off')(e.target.value)} />
      </F>
      <F label="Days" isNew hint={daysOn.length === 7 ? 'Every day.' : `${daysOn.length} of 7 days.`}>
        <span className="days" role="group" aria-label={`${what} days`}>
          {DAYS.map(([k, short, full]) => <button type="button" key={k} aria-pressed={daysOn.includes(k)} aria-label={full} disabled={!steward.ok} onClick={() => toggleDay(k)}>{short}</button>)}
        </span>
      </F>
      {noDays && <p className="err">Pick at least one day, or turn the schedule off.</p>}
      <F label="Time zone" isNew hint="The clock the on and off times follow.">
        <select className="sel" aria-label={`${what} time zone`} value={v.tz} disabled={!steward.ok} onChange={(e) => set('tz')(e.target.value)}>
          {tzs.map(([k, l]) => <option key={k} value={k}>{l}</option>)}
        </select>
      </F>
      <SaveRow can={steward.ok} dirty={dirty} ok={ok} busy={busy} msg={msg} onSave={save} onDiscard={() => { setV(base); setDirty(false); }} />
      <F label="By hand" hint={`${overrideText(override, on)}. On or Off holds for 2 hours, then the schedule takes back over.`}>
        <Seg label={`${what} by hand`} value={override ? override.mode : 'auto'} onChange={hand} disabled={!grow.ok} options={[['on', 'On'], ['off', 'Off'], ['auto', 'Schedule']]} />
      </F>
      {!grow.ok && <Lock why={grow.why} />}
    </Sec>
  );
}

// ---- safety --------------------------------------------------------------------------
function SafetySection() {
  const u = useUnit();
  const { state, actions } = u;
  const grow = gate(u.role, u.online, 'Grower');
  const steward = gate(u.role, u.online, 'Steward');
  const [ask, confirmNode] = useConfirm();
  const latched = state.latched || [];
  const needsReset = state.estop || latched.length > 0;
  const latchedText = latched.map(lockoutWords).join(', ');
  const locks = state.lockoutInfo || (state.lockouts || []).map((k) => ({ key: k, auto: !latched.includes(k) }));
  return (
    <Sec id="safety" title="Safety" tag="Grower+ · maintenance Steward">
      <F first label="Maintenance mode" hint="Pauses automatic watering. Lights keep running; watering by hand asks first.">
        <Switch label="Maintenance mode" checked={!!state.maintenance} disabled={!steward.ok} color="var(--warn)" onChange={(on) => ask(on
          ? { title: 'Turn on maintenance mode', confirmLabel: 'Turn on maintenance', body: 'Pause automatic watering across the rack while you work? Nothing waters by itself. Lights and fans keep running, and you can still water a shelf by hand.', onConfirm: async () => { if (await actions.setMaintenance(true)) u.say('Maintenance mode is on. The controller confirmed it.'); } }
          : { title: 'Leave maintenance mode', confirmLabel: 'Resume', body: 'Resume automatic watering? Shelves water by their own rules again on every shelf that is on.', onConfirm: async () => { if (await actions.setMaintenance(false)) u.say('Maintenance mode is off. The controller confirmed it.'); } })} />
      </F>
      {!steward.ok && <Lock why={'Maintenance mode: ' + steward.why} />}
      <F label="Emergency stop" hint={state.estop ? 'On now. Pump, valves and lights are held off.' : 'Pump, valves and lights off, and held off until someone resets.'}>
        {!state.estop && <button type="button" className="btn estop" disabled={!grow.ok} onClick={() => ask({
          title: 'Emergency stop', danger: true, confirmLabel: 'Stop everything',
          body: 'Stop everything now? Pump, valves and lights are switched off and held off until a Grower or Steward resets safety.',
          onConfirm: async () => { if (await actions.emergencyStop()) u.say('Emergency stop is on. The controller confirmed it.'); },
        })}>Emergency stop</button>}
        {needsReset && <button type="button" className="btn" disabled={!grow.ok} onClick={() => ask({
          title: 'Reset safety', confirmLabel: 'Reset',
          body: state.estop
            ? 'Clear the emergency stop? Automation resumes.' + (latched.length ? ' The latched lockout (' + latchedText + ') is cleared too.' : '') + ' A lockout that tracks a live condition, like a low reservoir, stays until the condition clears.'
            : 'Clear the latched lockout (' + latchedText + ')? ' + (latched.includes('pump_no_flow') ? 'It latched because the pump ran for a minute and the reservoir level did not go down.' : 'It latched because the pump ran past its limit.') + ' Look at the pump, the tray and the reservoir before you reset.',
          onConfirm: async () => { if (await actions.safetyReset()) u.say('Safety reset. The controller confirmed it.'); },
        })}>Reset safety</button>}
      </F>
      {!grow.ok && <Lock why={grow.why} />}
      <F stack label="Lockouts" isNew hint={locks.length ? 'Each latched lockout can be cleared on its own once you have checked the rack. Lockouts that follow a live condition clear themselves.' : 'None right now. A low reservoir or a pump that ran too long would show here, each with its own Clear.'}>
        {locks.length > 0 && (
          <div className="list" style={{ width: '100%' }}>
            {locks.map((l) => (
              <div key={l.key} className="row">
                <div>Watering locked out: {lockoutWords(l.key)}<small>{[l.reason, l.since ? 'since ' + dayClock(l.since) : '', l.auto ? 'clears by itself when that changes' : 'stays until someone clears it'].filter(Boolean).join(' · ')}</small></div>
                <div className="acts">{!l.auto && <button type="button" className="btn" disabled={!steward.ok} title={steward.why || undefined} onClick={() => ask({
                  title: 'Clear this lockout', confirmLabel: 'Clear lockout',
                  body: `Clear the lockout “${lockoutWords(l.key)}”? Watering can start again. Look at the pump, the tray and the reservoir first. Other lockouts stay as they are.`,
                  onConfirm: async () => { if (await actions.clearLockout(l.key)) u.say('Lockout cleared. The controller confirmed it.'); },
                })}>Clear</button>}</div>
              </div>
            ))}
          </div>
        )}
      </F>
      {locks.some((l) => !l.auto) && !steward.ok && <Lock why={'Clearing one lockout: ' + steward.why + ' A Grower can use Reset safety.'} />}
      {confirmNode}
    </Sec>
  );
}

// ---- notifications on this device ------------------------------------------------------
function NotifySection() {
  const { push } = useUnit();
  let body;
  if (!push) body = <p className="note">Notifications are set up on the live unit.</p>;
  else if (!push.signedIn) body = <Lock why="Sign in to get notifications on this device." />;
  else if (!push.supported) body = <p className="note">This browser cannot receive notifications. On an iPhone, add this page to the Home Screen first, then open it from there.</p>;
  else {
    const standalone = typeof window !== 'undefined' && window.matchMedia && window.matchMedia('(display-mode: standalone)').matches;
    const iosHint = /iPhone|iPad/.test(navigator.userAgent) && !standalone;
    const sub = push.enabled ? 'On. They arrive even with this page closed.'
      : push.permission === 'denied' ? 'Blocked for this site in the browser settings.'
        : iosHint ? 'On iPhone, add this page to the Home Screen first.'
          : push.busy ? 'Asking the browser…' : 'Off. Your browser will ask permission.';
    body = (
      <>
        <F first label="Notifications" hint={sub}>
          <Switch label="Notifications on this device" checked={!!push.enabled} disabled={push.busy} onChange={() => (push.enabled ? push.disable() : push.enable())} />
        </F>
        <F stack label="Tell me about">
          <div className="chips" role="group" aria-label="Kinds of notification">
            {PUSH_CATEGORIES.map((c) => {
              const onC = !!(push.enabled && push.prefs && push.prefs[c.k]);
              return <button type="button" key={c.k} className="chip toggle" aria-pressed={onC} disabled={!push.enabled} title={c.sub}
                onClick={() => push.setPref(c.k, !(push.prefs && push.prefs[c.k]))}>{onC ? '✓ ' : ''}{c.label}</button>;
            })}
          </div>
          <ul className="note" style={{ paddingLeft: 18, margin: '8px 0 0' }}>{PUSH_CATEGORIES.map((c) => <li key={c.k}><b style={{ display: 'inline', fontWeight: 500 }}>{c.label}:</b> {c.sub}</li>)}</ul>
        </F>
        <div className="btn-row">
          <button type="button" className="btn" disabled={!push.enabled || push.busy} onClick={push.test}>Send a test</button>
          {push.error && <span className="err" role="alert">{push.error}</span>}
          {push.tested && !push.error && <span className="okmsg" role="status">Test sent. Check this device.</span>}
        </div>
      </>
    );
  }
  return <Sec id="notify" title="Notifications on this device" tag="Each device" intro="Each signed-in phone or computer keeps its own switches.">{body}</Sec>;
}

// ---- people ---------------------------------------------------------------------------
const ROLE_NAMES = { admin: 'Steward', operator: 'Grower', viewer: 'Viewer' };
function PeopleSection() {
  const u = useUnit();
  const { svc, session } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const isSteward = u.role === 'Steward';
  const [ask, confirmNode] = useConfirm();
  const [users, setUsers] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [nu, setNu] = React.useState({ username: '', password: '', role: 'operator' });
  const [pw, setPw] = React.useState(null);
  const load = React.useCallback(() => (isSteward ? svc.listUsers().then((r) => setUsers(r.users || [])).catch((e) => setErr(e.message)) : Promise.resolve()), [svc, isSteward]);
  React.useEffect(() => { load(); }, [load]);
  const act = (p, done) => p.then(() => { setErr(''); if (done) u.say(done); return load(); }).catch((e) => setErr(e.message || 'That did not work.'));
  const add = () => act(svc.createUser(nu.username.trim(), nu.password, nu.role).then(() => setNu({ username: '', password: '', role: 'operator' })), `${nu.username.trim()} added.`);
  const self = session ? session.name : '';
  return (
    <Sec id="people" title="People" tag="Steward" intro="Stewards change settings. Growers water, drain and log batches. Viewers look. Every signed action is logged.">
      {!isSteward ? <Lock why={u.role ? `Only a Steward can see and change who has access. You are signed in as a ${u.role}.` : 'Sign in as a Steward to see who has access.'} /> : (
        <>
          <Lock why={steward.why} />
          <div className="list">
            {(users || []).map((p) => (
              <div key={p.username} className={'row' + (p.enabled ? '' : ' off')}>
                <div className="who"><span className="av" aria-hidden="true">{p.username.charAt(0)}</span>
                  <div>{p.username}{p.username === self ? ' · you' : ''}<small>{ROLE_NAMES[p.role] || p.role}{p.enabled ? '' : ' · turned off'}</small></div></div>
                <div className="acts">
                  <select className="sel" style={{ minWidth: 0, width: 'auto' }} aria-label={`Role for ${p.username}`} value={p.role} disabled={!steward.ok || p.username === self}
                    onChange={(e) => act(svc.updateUser(p.username, { role: e.target.value }), `${p.username} is now a ${ROLE_NAMES[e.target.value]}.`)}>
                    <option value="admin">Steward</option><option value="operator">Grower</option><option value="viewer">Viewer</option>
                  </select>
                  <button type="button" className="btn" disabled={!steward.ok} onClick={() => setPw({ username: p.username, value: '' })}>New password</button>
                  <button type="button" className="btn" disabled={!steward.ok || p.username === self} onClick={() => (p.enabled
                    ? ask({ title: 'Turn off sign-in', confirmLabel: 'Turn off', body: `Turn off ${p.username}'s sign-in? They are signed out and cannot sign in until you turn it back on.`, onConfirm: () => act(svc.updateUser(p.username, { enabled: false }), `${p.username}'s sign-in is off.`) })
                    : act(svc.updateUser(p.username, { enabled: true }), `${p.username}'s sign-in is back on.`))}>{p.enabled ? 'Turn off' : 'Turn on'}</button>
                  <button type="button" className="btn danger" disabled={!steward.ok || p.username === self} onClick={() => ask({
                    title: 'Delete person', danger: true, confirmLabel: 'Delete', body: `Delete ${p.username}? Their past actions stay in the log.`,
                    onConfirm: () => act(svc.deleteUser(p.username), `${p.username} deleted.`),
                  })}>Delete<span className="new">new</span></button>
                </div>
              </div>
            ))}
            {!users && !err && <p className="note">Reading the list…</p>}
          </div>
          <h4 className="mono" style={{ margin: '18px 0 4px', color: 'var(--faint)' }}>Add a person</h4>
          <div className="grid2">
            <label className="field"><span>Name</span><input value={nu.username} disabled={!steward.ok} autoComplete="off" onChange={(e) => setNu({ ...nu, username: e.target.value })} /></label>
            <label className="field"><span>Password, 8 characters or more</span><input type="password" value={nu.password} disabled={!steward.ok} autoComplete="new-password" onChange={(e) => setNu({ ...nu, password: e.target.value })} /></label>
            <label className="field"><span>Role</span><select value={nu.role} disabled={!steward.ok} onChange={(e) => setNu({ ...nu, role: e.target.value })}><option value="admin">Steward</option><option value="operator">Grower</option><option value="viewer">Viewer</option></select></label>
          </div>
          <div className="btn-row"><button type="button" className="btn primary" disabled={!steward.ok || nu.username.trim().length < 2 || nu.password.length < 8} onClick={add}>Add a person</button></div>
          {err && <p className="err" role="alert">{err}</p>}
        </>
      )}
      {pw && (
        <Modal title={`New password for ${pw.username}`} onClose={() => setPw(null)}>
          <label className="field"><span>Password, 8 characters or more</span><input type="password" autoComplete="new-password" value={pw.value} onChange={(e) => setPw({ ...pw, value: e.target.value })} data-autofocus /></label>
          <div className="btn-row">
            <button type="button" className="btn" onClick={() => setPw(null)}>Cancel</button>
            <button type="button" className="btn primary" disabled={pw.value.length < 8} onClick={() => { act(svc.updateUser(pw.username, { password: pw.value }), `New password set for ${pw.username}.`); setPw(null); }}>Set password</button>
          </div>
        </Modal>
      )}
      {confirmNode}
    </Sec>
  );
}

// ---- control box ------------------------------------------------------------------------
const fmtAgo = (sec) => {
  if (sec == null) return '';
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  return d > 0 ? `${d} ${d === 1 ? 'day' : 'days'} ${h} h` : h > 0 ? `${h} h ${m} min` : m > 0 ? `${m} min` : 'Under a minute';
};
const signalWord = (dbm, pct) => {
  if (dbm != null) return dbm >= -60 ? 'Strong' : dbm >= -70 ? 'Good' : dbm >= -78 ? 'Weak' : 'Very weak';
  if (pct != null) return pct >= 70 ? 'Strong' : pct >= 50 ? 'Good' : pct >= 30 ? 'Weak' : 'Very weak';
  return '';
};
function BoxSection() {
  const u = useUnit();
  const { svc } = u;
  const signed = !!u.role;
  const [box, setBox] = React.useState(null);
  const [err, setErr] = React.useState('');
  React.useEffect(() => {
    if (!signed) return undefined;
    let alive = true;
    const tick = () => svc.box().then((b) => { if (alive) { setBox(b); setErr(''); } }).catch((e) => { if (alive) setErr((e && e.message) || 'The box did not answer.'); });
    tick();
    const t = setInterval(tick, 30000);
    return () => { alive = false; clearInterval(t); };
  }, [svc, signed]);
  const n = box && box.network;
  const sig = n && n.kind === 'wifi' ? signalWord(n.signal_dbm, n.signal_percent) : '';
  const items = box ? [
    ['Network', n ? (n.kind === 'wifi' ? 'Wi-Fi · ' : 'Cable · ') + (n.name || n.interface || '') : 'Not reported'],
    n && n.kind === 'wifi' && sig ? ['Signal', sig + (n.signal_dbm != null ? ' · ' + n.signal_dbm + ' dBm' : n.signal_percent != null ? ' · ' + n.signal_percent + '%' : '')] : null,
    n && n.address ? ['Address', n.address] : null,
    ['Build', ((box.build || '').split('-')[0] || 'Unknown') + (box.installed_at ? ' · ' + new Date(box.installed_at).toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) : box.simulation ? ' · simulator' : '')],
    ['Controller running', fmtAgo(box.daemon_uptime_seconds)],
    box.host_uptime_seconds != null ? ['Box powered on', fmtAgo(box.host_uptime_seconds)] : null,
    box.cpu_temp_c != null ? ['Processor', Math.round(box.cpu_temp_c) + ' °C'] : null,
    box.disk_free_bytes != null ? ['Storage free', (box.disk_free_bytes / 1e9).toFixed(1) + (box.disk_size_bytes ? ' of ' + (box.disk_size_bytes / 1e9).toFixed(0) : '') + ' GB'] : null,
  ].filter(Boolean) : [];
  return (
    <Sec id="box" title="Control box" tag="Signed in" intro="What the box itself reports, read every 30 seconds. Anything it cannot report is left out, never guessed.">
      {!signed && <Lock why="Sign in to see the box's network and build." />}
      {signed && !box && !err && <p className="note">Asking the box…</p>}
      {signed && err && !box && <p className="err">{err}</p>}
      {box && <div className="kv">{items.map(([k, val]) => <div key={k}><span>{k}</span><b>{val}</b></div>)}</div>}
      {box && box.hostname && <p className="note">Host name {box.hostname}{box.time ? ' · box clock ' + clockOf(box.time) : ''}</p>}
    </Sec>
  );
}

export function SettingsPage({ section }) {
  const u = useUnit();
  const [cfg, reload] = useRackConfig(u.svc);
  React.useEffect(() => {
    if (!section) return undefined;
    const t = setTimeout(() => { const el = document.getElementById(section); if (el) el.scrollIntoView({ block: 'start' }); }, 50);
    return () => clearTimeout(t);
  }, [section]);
  const jump = (id) => (e) => { e.preventDefault(); const el = document.getElementById(id); if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' }); history.replaceState(null, '', '#settings/' + id); };
  return (
    <>
      <a className="back" href="#rack">← Rack</a>
      <h2 className="page">Rack settings</h2>
      <p className="sub">Everything that applies to the whole rack. Each section says who can change it.</p>
      <nav className="tocchips" aria-label="Sections on this page">{SECTIONS.map(([id, label]) => <a key={id} href={'#settings/' + id} onClick={jump(id)}>{CHIP[id] || label}</a>)}</nav>
      <div className="layout">
        <aside><nav className="toc" aria-label="Sections on this page">
          {SECTIONS.map(([id, label, role]) => <a key={id} href={'#settings/' + id} onClick={jump(id)}>{label}<span className="role">{role}</span></a>)}
        </nav></aside>
        <div>
          {!u.role && <Lock why="Everything here is readable. Sign in to change it."><button type="button" className="btn small" onClick={u.openSignIn}>Sign in</button></Lock>}
          <AutoSection cfg={cfg} reload={reload} />
          <ScheduleSection which="lights" cfg={cfg} reload={reload} />
          <ScheduleSection which="fans" cfg={cfg} reload={reload} />
          <SafetySection />
          <NotifySection />
          <Sec id="cams" title="Cameras" tag="Steward"><CameraSettingsSection /></Sec>
          <PeopleSection />
          <BoxSection />
        </div>
      </div>
    </>
  );
}
