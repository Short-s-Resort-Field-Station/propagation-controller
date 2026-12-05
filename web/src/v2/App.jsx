// The control center shell: status rail, banners, the page for the current
// hash, the phone tab bar, sign-in and the shared confirm for the e-stop.
// Everything on it reads the `unit` passed in (live from main-dashboard.jsx,
// demo data from preview.jsx), so the same screens render in both.
import React from 'react';
import { UnitCtx, Modal, Confirm, useTheme, gate } from './ui.jsx';
import { deriveAlerts } from './alerts.js';
import { lockoutWords } from './events.js';
import { RackPage } from './RackPage.jsx';
import { ShelfPage } from './ShelfPage.jsx';
import { SettingsPage } from './SettingsPage.jsx';
import { BatchesPage } from './BatchesPage.jsx';
import { CamerasPage } from './CamerasPage.jsx';
import { HistoryPage } from './HistoryPage.jsx';
import { AlertsPage } from './AlertsPage.jsx';

// ---- routes ------------------------------------------------------------------
// Old links keep working: #dashboard -> Rack, #shelves / #shelf -> Shelves,
// #environmental -> History, #controls -> Settings. New: #shelf-N, and a
// section after a slash (#settings/people, #shelf-2/water).
export function parseRoute(hash) {
  const h = String(hash || '').replace(/^#/, '').toLowerCase();
  const [head, section = ''] = h.split('/');
  const m = /^(shelf|history)-(\d+)$/.exec(head);
  if (m) return { page: m[1] === 'shelf' ? 'shelf' : 'history', n: String(Number(m[2])).padStart(2, '0'), section };
  const page = {
    '': 'rack', rack: 'rack', dashboard: 'rack',
    shelves: 'shelf', shelf: 'shelf',
    batches: 'batches', cameras: 'cameras',
    history: 'history', environmental: 'history',
    settings: 'settings', controls: 'settings',
    alerts: 'alerts',
  }[head];
  return { page: page || 'rack', n: null, section };
}
function useRoute() {
  const [r, setR] = React.useState(() => parseRoute(typeof location !== 'undefined' ? location.hash : ''));
  React.useEffect(() => {
    const on = () => { setR(parseRoute(location.hash)); };
    window.addEventListener('hashchange', on);
    return () => window.removeEventListener('hashchange', on);
  }, []);
  return r;
}

const NAV = [
  ['rack', '#rack', 'Rack', '◫'],
  ['shelf', '#shelves', 'Shelves', '▦'],
  ['batches', '#batches', 'Batches', '☷'],
  ['cameras', '#cameras', 'Cameras', '◉'],
  ['history', '#history', 'History', '◷'],
  ['settings', '#settings', 'Settings', '⚙︎'],
];

const LAMP = { Operational: '', Watering: 'water', Draining: 'water', Maintenance: 'warn', 'Locked Out': 'bad', Fault: 'bad' };
const STATUS_WORDS = { Operational: 'Running normally', Watering: 'Watering', Draining: 'Draining back', Maintenance: 'Maintenance', 'Locked Out': 'Locked out', Fault: 'Needs attention' };

// ---- sign in / first boot -------------------------------------------------------
function SignIn({ svc, onDone, onClose }) {
  const [u, setU] = React.useState('');
  const [p, setP] = React.useState('');
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const submit = (e) => {
    e.preventDefault();
    if (busy || !u || !p) return;
    setBusy(true); setErr('');
    svc.login(u, p).then((r) => onDone(r.user)).catch((x) => { setErr(x.message || 'Could not sign in.'); setBusy(false); });
  };
  return (
    <Modal title="Sign in" onClose={onClose}>
      <form onSubmit={submit}>
        <label className="field"><span>Name</span><input autoComplete="username" value={u} onChange={(e) => setU(e.target.value)} data-autofocus /></label>
        <label className="field"><span>Password</span><input type="password" autoComplete="current-password" value={p} onChange={(e) => setP(e.target.value)} /></label>
        {err && <p className="err" role="alert" style={{ marginTop: 10 }}>{err}</p>}
        <p className="note">Everything you do signed in is logged with your name.</p>
        <div className="btn-row">
          <button type="button" className="btn" onClick={onClose}>Cancel</button>
          <button type="submit" className="btn primary" disabled={busy || !u || !p}>{busy ? 'Signing in…' : 'Sign in'}</button>
        </div>
      </form>
    </Modal>
  );
}

function Setup({ svc, onDone }) {
  const [u, setU] = React.useState('');
  const [p, setP] = React.useState('');
  const [c, setC] = React.useState('');
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const ok = u.trim().length >= 2 && p.length >= 8 && p === c;
  const submit = (e) => {
    e.preventDefault();
    if (!ok || busy) return;
    setBusy(true); setErr('');
    svc.setup(u.trim(), p).then((r) => onDone(r.user)).catch((x) => { setErr(x.message || 'Could not set up.'); setBusy(false); });
  };
  return (
    <Modal title="Set up this unit" closeOnScrim={false}>
      <form onSubmit={submit}>
        <p>Create the Steward account. It has full control and adds everyone else.</p>
        <label className="field"><span>Steward name</span><input value={u} onChange={(e) => setU(e.target.value)} data-autofocus autoComplete="username" /></label>
        <label className="field"><span>Password, 8 characters or more</span><input type="password" value={p} onChange={(e) => setP(e.target.value)} autoComplete="new-password" /></label>
        <label className="field"><span>Password again</span><input type="password" value={c} onChange={(e) => setC(e.target.value)} autoComplete="new-password" /></label>
        {p && c && p !== c && <p className="err">The passwords do not match.</p>}
        {err && <p className="err" role="alert">{err}</p>}
        <div className="btn-row"><button type="submit" className="btn primary" disabled={!ok || busy}>{busy ? 'Creating…' : 'Create and sign in'}</button></div>
      </form>
    </Modal>
  );
}

// ---- the shell ------------------------------------------------------------------
export function App({ unit }) {
  const [theme, toggleTheme] = useTheme();
  const route = useRoute();
  const { state, actions, session, svc } = unit;
  const role = session ? session.role : null;
  const online = state.connection !== 'offline';
  const [showSignIn, setShowSignIn] = React.useState(false);
  const [askOut, setAskOut] = React.useState(false);
  const [estopAsk, setEstopAsk] = React.useState(false);
  const [maintAsk, setMaintAsk] = React.useState(false);
  const [ok, setOk] = React.useState(null);
  const okTimer = React.useRef(0);
  const say = React.useCallback((text) => {
    clearTimeout(okTimer.current);
    setOk(text);
    okTimer.current = setTimeout(() => setOk(null), 4500);
  }, []);
  React.useEffect(() => () => clearTimeout(okTimer.current), []);
  React.useEffect(() => { if (unit.signInRequest) setShowSignIn(true); }, [unit.signInRequest]);

  // Alerts: what the page works out, plus the cameras' own (server acked).
  const derived = React.useMemo(() => deriveAlerts(state), [state]);
  const [acked, setAcked] = React.useState({});
  const liveIds = derived.map((a) => a.id).sort().join(',');
  React.useEffect(() => {
    setAcked((a) => {
      const keep = {};
      liveIds.split(',').forEach((id) => { if (id && a[id]) keep[id] = true; });
      return Object.keys(keep).length === Object.keys(a).length ? a : keep;
    });
  }, [liveIds]);
  // The camera add-on's alerts, read only while it is installed and answering
  // (docs/ADDONS.md); without it there are none.
  const camReady = !!(unit.cameras && unit.cameras.installed && unit.cameras.up);
  const [cam, setCam] = React.useState({ alerts: [], loaded: false });
  const loadCam = React.useCallback(() => (camReady
    ? svc.vision.status()
      .then((r) => setCam({ alerts: (r && r.alerts) || [], loaded: true }))
      .catch(() => setCam((c) => ({ ...c, loaded: true })))
    : Promise.resolve(setCam({ alerts: [], loaded: true }))), [svc, camReady]);
  React.useEffect(() => { loadCam(); const t = setInterval(loadCam, 60000); return () => clearInterval(t); }, [loadCam]);
  const openDerived = derived.filter((a) => !acked[a.id]);
  const openCam = cam.alerts.filter((a) => !a.acked_at);
  const alertCount = openDerived.length + openCam.length;

  const ctx = React.useMemo(() => ({
    ...unit, role, online, say, route,
    alerts: { derived, open: openDerived, acked, camera: cam.alerts, cameraLoaded: cam.loaded, reloadCamera: loadCam,
      ack: (id) => setAcked((a) => ({ ...a, [id]: true })),
      ackAll: () => setAcked((a) => { const n = { ...a }; derived.forEach((x) => { n[x.id] = true; }); return n; }) },
    openSignIn: () => setShowSignIn(true),
  }), [unit, role, online, say, route, derived, acked, cam, loadCam]); // eslint-disable-line react-hooks/exhaustive-deps

  const needsReset = state.estop || (state.latched || []).length > 0;
  const stopGate = gate(role, online, 'Grower');
  const maintGate = gate(role, online, 'Steward');
  const latchedText = (state.latched || []).map(lockoutWords).join(', ');
  const estopBody = state.estop
    ? 'Clear the emergency stop? Automation resumes.' + ((state.latched || []).length ? ' The latched lockout (' + latchedText + ') is cleared too.' : '') + ' A lockout that tracks a live condition, like a low reservoir, stays until the condition clears.'
    : (state.latched || []).length
      ? 'Clear the latched lockout (' + latchedText + ')? ' + ((state.latched || []).includes('pump_no_flow') ? 'It latched because the pump ran for a minute and the reservoir level did not go down.' : 'It latched because the pump ran past its limit.') + ' Look at the pump, the tray and the reservoir before you reset.'
      : 'Stop everything now? Pump, valves and lights are switched off and held off until a Grower or Steward resets safety.';
  const doEstop = async () => {
    const done = await (needsReset ? actions.safetyReset() : actions.emergencyStop());
    if (done) say(needsReset ? 'Safety reset. The controller confirmed it.' : 'Emergency stop is on. The controller confirmed it.');
    setEstopAsk(false);
  };

  if (unit.setupRequired) {
    return <div className="v2" data-theme={theme}><Setup svc={svc} onDone={(u) => unit.onSignedIn(u, true)} /></div>;
  }

  const page = route.page;
  const autoLocks = (state.lockoutInfo || []).filter((l) => l.auto !== false);
  return (
    <UnitCtx.Provider value={ctx}>
      <div className="v2">
        <a href="#main" className="sr" onFocus={(e) => e.currentTarget.classList.remove('sr')} onBlur={(e) => e.currentTarget.classList.add('sr')}>Skip to the page</a>
        <div className="wrap">
          <header className="rail">
            <span className={'lamp ' + (online ? (LAMP[state.rackStatus] || '') : 'bad')} aria-hidden="true"></span>
            <h1><a href="#rack">Propagation Unit 01</a></h1>
            <span className="sr" aria-live="polite">{online ? STATUS_WORDS[state.rackStatus] || state.rackStatus : 'Out of reach'}</span>
            <nav className="navs" aria-label="Sections">
              {NAV.map(([k, href, label]) => <a key={k} href={href} aria-current={page === k ? 'page' : undefined}>{label}</a>)}
            </nav>
            <div className="right">
              <button type="button" className="ghost theme" onClick={toggleTheme} aria-label={theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}>{theme === 'dark' ? '☀︎' : '☾'}</button>
              <a className={'ghost' + (alertCount ? ' hot' : '')} href="#alerts" aria-current={page === 'alerts' ? 'page' : undefined} aria-label={`Alerts, ${alertCount} open`}>
                <span className="lbl">Alerts</span><span className="n">{alertCount}</span></a>
              {stopGate.ok && (
                <button type="button" className="ghost estop" onClick={() => setEstopAsk(true)}>{needsReset ? 'Reset safety' : 'E-stop'}</button>
              )}
              {session
                ? <button type="button" className="ghost" onClick={() => setAskOut(true)} aria-label={`Signed in as ${session.name}, ${session.role}. Sign out`}><span className="lbl">{session.name} · </span>{session.role}</button>
                : <button type="button" className="ghost" onClick={() => setShowSignIn(true)}>Sign in</button>}
            </div>
          </header>

          <div className="banners" aria-live="polite">
            {!online && (
              <div className="banner bad" role="status"><span className="t"><b>The controller is out of reach.</b> {state.lastSync && state.lastSync !== '—'
                ? `Showing what it last said at ${state.lastSync}. Trying again; buttons are paused until it answers.`
                : 'Nothing has come through yet. Trying again; buttons are paused until it answers.'}</span></div>
            )}
            {state.estop && (
              <div className="banner bad" role="status"><span className="t"><b>Emergency stop is on.</b> Pump, valves and lights are held off until someone resets safety.</span>
                {stopGate.ok ? <button type="button" className="btn" onClick={() => setEstopAsk(true)}>Reset safety</button> : <span className="why">{stopGate.why}</span>}</div>
            )}
            {!state.estop && (state.latched || []).length > 0 && (
              <div className="banner bad" role="status"><span className="t"><b>Watering is locked out:</b> {latchedText}. It stays locked until someone resets it.</span>
                {stopGate.ok ? <button type="button" className="btn" onClick={() => setEstopAsk(true)}>Reset safety</button> : <span className="why">{stopGate.why}</span>}</div>
            )}
            {autoLocks.length > 0 && (
              <div className="banner warn" role="status"><span className="t"><b>Pump locked out while</b> {autoLocks.map((l) => lockoutWords(l.key)).join(', ')}. It clears by itself when that changes.</span></div>
            )}
            {state.maintenance && (
              <div className="banner warn" role="status"><span className="t"><b>Maintenance mode.</b> Automatic watering is paused. Lights keep running; watering by hand asks first.</span>
                {maintGate.ok ? <button type="button" className="btn" onClick={() => setMaintAsk(true)}>Resume</button> : <span className="why">{maintGate.why}</span>}</div>
            )}
          </div>

          <main id="main" tabIndex={-1}>
            {page === 'rack' && <RackPage />}
            {page === 'shelf' && <ShelfPage n={route.n} section={route.section} />}
            {page === 'settings' && <SettingsPage section={route.section} />}
            {page === 'batches' && <BatchesPage />}
            {page === 'cameras' && <CamerasPage />}
            {page === 'history' && <HistoryPage n={route.n} />}
            {page === 'alerts' && <AlertsPage />}
          </main>
        </div>

        <nav className="tabbar" aria-label="Sections">
          {NAV.map(([k, href, label, icon]) => (
            <a key={k} href={href} aria-current={page === k ? 'page' : undefined}><span aria-hidden="true">{icon}</span>{label}</a>
          ))}
        </nav>

        {(state.toast || ok) && (
          <div className="toast" role={state.toast ? 'alert' : 'status'}>
            <span>{state.toast ? state.toast.text : ok}</span>
            <button type="button" onClick={() => { if (state.toast) actions.dismissToast(); else setOk(null); }} aria-label="Dismiss">✕</button>
          </div>
        )}

        {showSignIn && <SignIn svc={svc} onClose={() => setShowSignIn(false)} onDone={(u) => { unit.onSignedIn(u); setShowSignIn(false); }} />}
        {askOut && <Confirm title="Sign out" body={`Sign out ${session ? session.name : ''}? Changes you have not saved are dropped.`} confirmLabel="Sign out"
          onCancel={() => setAskOut(false)} onConfirm={() => { unit.signOut(); setAskOut(false); }} />}
        {maintAsk && <Confirm title="Leave maintenance mode" confirmLabel="Resume" body="Resume automatic watering? Shelves water by their own rules again on every shelf that is on."
          onCancel={() => setMaintAsk(false)} onConfirm={async () => { if (await actions.setMaintenance(false)) say('Maintenance mode is off. The controller confirmed it.'); setMaintAsk(false); }} />}
        {estopAsk && <Confirm title={needsReset ? 'Reset safety' : 'Emergency stop'} body={estopBody}
          confirmLabel={needsReset ? 'Reset' : 'Stop everything'} danger={!needsReset}
          onCancel={() => setEstopAsk(false)} onConfirm={doEstop} />}
      </div>
    </UnitCtx.Provider>
  );
}
