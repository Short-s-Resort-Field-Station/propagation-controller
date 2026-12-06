// Rack settings: everything that applies to the whole rack and is set rather
// than run: the watering window and reservoir cutoff, the lights and fans
// schedules, lockouts, this device's notifications, people and the control
// box. Switching automation, maintenance and running lights or fans by hand
// is on the Rack page; each setting lives in one place.
import React from 'react';
import { ROLE_NAMES } from '../common/roles.js';
import { useUnit, gate, Switch, Num, Sec, F, Lock, Modal, useConfirm, clockOf, dayClock } from './ui.jsx';
import { useRackConfig, saveSchedule, saveRackSettings, validHHMM } from './rackdata.js';
import { lockoutWords } from './events.js';

const SECTIONS = [
  ['auto', 'Watering'], ['lights', 'Lights'], ['fans', 'Fans'], ['safety', 'Safety'],
  ['notify', 'Notifications'], ['people', 'People'], ['box', 'Control box'],
];

function SaveRow({ dirty, ok, busy, msg, onSave, onDiscard, can, label = 'Save' }) {
  return (
    <div className="btn-row">
      <button type="button" className="btn primary" disabled={!can || !dirty || !ok || busy} onClick={onSave}>{busy ? 'Saving…' : label}</button>
      {dirty && <button type="button" className="btn" disabled={busy} onClick={onDiscard}>Discard</button>}
      {msg && <span className={msg.ok ? 'okmsg' : 'err'} role="status">{msg.text}</span>}
    </div>
  );
}

// A lock note only for someone signed in without the role; the page says
// once, at the top, that signing in is needed.
const RoleLock = ({ g }) => { const u = useUnit(); return u.role ? <Lock why={g.why} /> : null; };

// ---- watering: the window and the reservoir cutoff ---------------------------------
function AutoSection({ cfg, reload }) {
  const u = useUnit();
  const { state, actions, svc } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const base = React.useMemo(() => {
    const w = state.automation && state.automation.window;
    const safety = cfg && cfg.settings && cfg.settings.safety;
    return { start: w ? w.start : '', end: w ? w.end : '', minReservoir: safety && safety.min_reservoir_level != null ? safety.min_reservoir_level : state.reservoirCutoff };
  }, [state.automation, cfg, state.reservoirCutoff]);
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
      setMsg({ ok: true, text: 'Saved ✓' });
    } catch (e) { setMsg({ ok: false, text: (e && e.message) || 'Could not save.' }); }
    setBusy(false);
  };
  return (
    <Sec id="auto" title="Watering">
      <RoleLock g={steward} />
      <F first label="Watering window" hint={hasWin ? 'Soaks may start from the first time; no new soak after the second.' : 'Blank: soaks may start any time.'}>
        <input className="time-in" type="time" aria-label="Watering window opens" value={v.start} disabled={!steward.ok} onChange={(e) => set('start')(e.target.value)} /> to
        <input className="time-in" type="time" aria-label="Watering window closes" value={v.end} disabled={!steward.ok} onChange={(e) => set('end')(e.target.value)} />
        {hasWin && <button type="button" className="btn small" disabled={!steward.ok} onClick={() => { set('start')(''); set('end')(''); }}>Clear</button>}
      </F>
      {!winOk && <p className="err">Set both times, and make them different, or clear both.</p>}
      <F label="Reservoir cutoff" hint="The pump locks out below this level.">
        <Num label="Reservoir cutoff, percent" value={v.minReservoir} onChange={set('minReservoir')} min={5} max={60} unit="%" disabled={!steward.ok} />
      </F>
      <SaveRow can={steward.ok} dirty={dirty} ok={ok} busy={busy} msg={msg} onSave={save} onDiscard={() => { setV(base); setDirty(false); }} />
    </Sec>
  );
}

// ---- lights and fans: the schedule ----------------------------------------------------
function ScheduleSection({ which, cfg, reload }) {
  const u = useUnit();
  const { actions, svc } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const what = which === 'lights' ? 'Lights' : 'Fans';
  const sch = cfg && cfg[which];
  const base = React.useMemo(() => (sch ? { enabled: !!sch.enabled, on: sch.on_time || '', off: sch.off_time || '' } : null), [sch]);
  const [v, setV] = React.useState(base);
  const [dirty, setDirty] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [msg, setMsg] = React.useState(null);
  React.useEffect(() => { if (!dirty) setV(base); }, [base]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k) => (x) => { setV((p) => ({ ...p, [k]: x })); setDirty(true); setMsg(null); };
  const title = which === 'lights' ? 'Lights' : 'Circulation fans';
  if (!v) {
    return <Sec id={which} title={title}><p className="note">{cfg ? `No ${what.toLowerCase()} schedule is set on the controller.` : 'Reading the schedule…'}</p></Sec>;
  }
  const ok = validHHMM(v.on) && validHHMM(v.off) && v.on !== v.off;
  const save = async () => {
    setBusy(true); setMsg(null);
    try {
      // Every day: the rack runs daily, so the stored day list is cleared.
      await saveSchedule(svc, which, { enabled: v.enabled, on_time: v.on, off_time: v.off, days: [] });
      setDirty(false); await reload(); await actions.refresh();
      setMsg({ ok: true, text: 'Saved ✓' });
    } catch (e) { setMsg({ ok: false, text: (e && e.message) || 'Could not save.' }); }
    setBusy(false);
  };
  return (
    <Sec id={which} title={title}>
      <RoleLock g={steward} />
      <F first label="Schedule" hint={v.enabled ? 'Runs every day' : 'Off: the relay only moves by hand'}>
        <Switch label={`${what} schedule`} checked={v.enabled} onChange={set('enabled')} disabled={!steward.ok} />
      </F>
      <F label={`${what} on at`}>
        <input className="time-in" type="time" aria-label={`${what} on at`} value={v.on} disabled={!steward.ok} onChange={(e) => set('on')(e.target.value)} />
      </F>
      <F label={`${what} off at`} hint={v.on && v.off && v.off < v.on ? 'Spans midnight' : undefined}>
        <input className="time-in" type="time" aria-label={`${what} off at`} value={v.off} disabled={!steward.ok} onChange={(e) => set('off')(e.target.value)} />
      </F>
      <SaveRow can={steward.ok} dirty={dirty} ok={ok} busy={busy} msg={msg} onSave={save} onDiscard={() => { setV(base); setDirty(false); }} />
    </Sec>
  );
}

// ---- safety: lockouts and the reset ----------------------------------------------------------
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
    <Sec id="safety" title="Safety">
      {needsReset && (
        <F first label="Reset safety" hint={state.estop ? 'Emergency stop active: pump, valves and lighting held off.' : 'A lockout is latched.'}>
          <button type="button" className="btn" disabled={!grow.ok} onClick={() => ask({
            title: 'Reset safety', confirmLabel: 'Reset',
            body: state.estop
              ? 'Clear the emergency stop? Automation resumes.' + (latched.length ? ' The latched lockout (' + latchedText + ') is cleared too.' : '') + ' A lockout that tracks a live condition, like a low reservoir, stays until the condition clears.'
              : 'Clear the latched lockout (' + latchedText + ')? ' + (latched.includes('pump_no_flow') ? 'It latched because the pump ran for a minute and the reservoir level did not go down.' : 'It latched because the pump ran past its limit.') + ' Look at the pump, the tray and the reservoir before you reset.',
            onConfirm: async () => { if (await actions.safetyReset()) u.say('Safety reset.'); },
          })}>Reset safety</button>
        </F>
      )}
      {needsReset && <RoleLock g={grow} />}
      <F stack first={!needsReset} label="Lockouts" hint={locks.length ? undefined : 'None.'}>
        {locks.length > 0 && (
          <div className="list" style={{ width: '100%' }}>
            {locks.map((l) => (
              <div key={l.key} className="row">
                <div>{lockoutWords(l.key)}<small>{[l.reason, l.since ? 'since ' + dayClock(l.since) : '', l.auto ? 'clears by itself' : 'latched'].filter(Boolean).join(' · ')}</small></div>
                <div className="acts">{!l.auto && <button type="button" className="btn" disabled={!steward.ok} title={steward.why || undefined} onClick={() => ask({
                  title: 'Clear this lockout', confirmLabel: 'Clear lockout',
                  body: `Clear the lockout “${lockoutWords(l.key)}”? Watering can start again. Look at the pump, the tray and the reservoir first. Other lockouts stay as they are.`,
                  onConfirm: async () => { if (await actions.clearLockout(l.key)) u.say('Lockout cleared.'); },
                })}>Clear</button>}</div>
              </div>
            ))}
          </div>
        )}
      </F>
      {locks.some((l) => !l.auto) && u.role && !steward.ok && <Lock why={'Clearing one lockout: ' + steward.why + ' A Grower can use Reset safety.'} />}
      {confirmNode}
    </Sec>
  );
}

// ---- notifications on this device ------------------------------------------------------
function NotifySection() {
  const { push } = useUnit();
  let body;
  if (!push) body = <p className="note">Notifications are set up on the live unit.</p>;
  else if (!push.signedIn) body = <p className="note">Sign in to receive notifications on this device.</p>;
  else if (!push.supported) body = <p className="note">This browser cannot receive push notifications. On an iPhone, add the dashboard to the Home Screen first, then open it from there.</p>;
  else {
    const standalone = typeof window !== 'undefined' && window.matchMedia && window.matchMedia('(display-mode: standalone)').matches;
    const iosHint = /iPhone|iPad/.test(navigator.userAgent) && !standalone;
    const sub = push.enabled ? 'On · arrives even with the dashboard closed'
      : push.permission === 'denied' ? 'Blocked for this site in the browser settings'
        : iosHint ? 'On iPhone, add to Home Screen first'
          : push.busy ? 'Asking the browser…' : 'Off';
    body = (
      <>
        <F first label="Notifications on this device" hint={sub}>
          <Switch label="Notifications on this device" checked={!!push.enabled} disabled={push.busy} onChange={() => (push.enabled ? push.disable() : push.enable())} />
        </F>
        {(push.categories || []).map((c) => (
          <F key={c.k} label={c.label} hint={c.sub}>
            <Switch label={c.label} checked={!!(push.enabled && push.prefs && push.prefs[c.k])} disabled={!push.enabled}
              onChange={() => push.setPref(c.k, !(push.prefs && push.prefs[c.k]))} />
          </F>
        ))}
        <div className="btn-row">
          <button type="button" className="btn" disabled={!push.enabled || push.busy} onClick={push.test}>Send test</button>
          {push.error && <span className="err" role="alert">{push.error}</span>}
          {push.tested && !push.error && <span className="okmsg" role="status">Test sent · check the phone</span>}
        </div>
        <p className="note">Each signed-in device keeps its own switches.</p>
      </>
    );
  }
  return <Sec id="notify" title="Notifications on this device">{body}</Sec>;
}

// ---- people ---------------------------------------------------------------------------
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
    <Sec id="people" title="People">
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
                    onConfirm: () => act(svc.removeUser(p.username), `${p.username} deleted.`),
                  })}>Delete</button>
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
          <p className="note">Stewards change settings. Growers water, drain and log batches. Viewers look.</p>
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
    <Sec id="box" title="Control box">
      {!signed && <p className="note">Sign in to see the box’s network and build.</p>}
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
      <nav className="tocchips" aria-label="Sections on this page">{SECTIONS.map(([id, label]) => <a key={id} href={'#settings/' + id} onClick={jump(id)}>{label}</a>)}</nav>
      <div className="layout">
        <aside><nav className="toc" aria-label="Sections on this page">
          {SECTIONS.map(([id, label]) => <a key={id} href={'#settings/' + id} onClick={jump(id)}>{label}</a>)}
        </nav></aside>
        <div>
          {!u.role && <Lock why="Read-only. Sign in as a Steward to change settings."><button type="button" className="btn small" onClick={u.openSignIn}>Sign in</button></Lock>}
          <AutoSection cfg={cfg} reload={reload} />
          <ScheduleSection which="lights" cfg={cfg} reload={reload} />
          <ScheduleSection which="fans" cfg={cfg} reload={reload} />
          <SafetySection />
          <NotifySection />
          <PeopleSection />
          <BoxSection />
        </div>
      </div>
    </>
  );
}
