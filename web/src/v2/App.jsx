// The control center shell: status rail, banners, the page for the current
// hash, the phone tab bar, sign-in and the shared confirm for the e-stop.
// Everything on it reads the `unit` passed in (live from main-dashboard.jsx,
// demo data from preview.jsx), so the same screens render in both.
import React from 'react';
import { UnitCtx, Modal, Confirm, useTheme, gate } from './ui.jsx';
import { deriveAlerts } from './alerts.js';
import { lockoutWords } from './events.js';
import { RACK_STATUS } from '../design/vocabulary.js';
import { ForestMark } from '../design/gauges.jsx';
import { RackPage } from './RackPage.jsx';
import { ShelfPage } from './ShelfPage.jsx';
import { SettingsPage } from './SettingsPage.jsx';
import { BatchesPage } from './BatchesPage.jsx';
import { AddonTab, addonModuleUrl } from './AddonTab.jsx';
import { BASE } from '../live/api.js';
import { HistoryPage } from './HistoryPage.jsx';
import { AlertsPage } from './AlertsPage.jsx';

// ---- routes ------------------------------------------------------------------
// Old links keep working: #dashboard -> Rack, #shelves / #shelf -> Shelves,
// #environmental -> History, #controls -> Settings. New: #shelf-N, and a
// section after a slash (#settings/people, #shelf-2/water). An add-on's tab
// is #<its name>; the shelf cameras keep their old #cameras.
const ADDON_ALIASES = { cameras: 'vision' };
export const addonHash = (name) => '#' + (Object.keys(ADDON_ALIASES).find((k) => ADDON_ALIASES[k] === name) || name);
export function parseRoute(hash, addonNames = []) {
  const h = String(hash || '').replace(/^#/, '').toLowerCase();
  const [head, section = ''] = h.split('/');
  const m = /^(shelf|history)-(\d+)$/.exec(head);
  if (m) return { page: m[1] === 'shelf' ? 'shelf' : 'history', n: String(Number(m[2])).padStart(2, '0'), section };
  const page = {
    '': 'rack', rack: 'rack', dashboard: 'rack',
    shelves: 'shelf', shelf: 'shelf',
    batches: 'batches',
    history: 'history', environmental: 'history',
    settings: 'settings', controls: 'settings',
    alerts: 'alerts',
  }[head];
  if (page) return { page, n: null, section };
  const addon = ADDON_ALIASES[head] || head;
  if (addonNames.includes(addon)) return { page: 'addon', name: addon, n: null, section };
  return { page: 'rack', n: null, section };
}
function useHash() {
  const [h, setH] = React.useState(() => (typeof location !== 'undefined' ? location.hash : ''));
  React.useEffect(() => {
    const on = () => setH(location.hash);
    window.addEventListener('hashchange', on);
    return () => window.removeEventListener('hashchange', on);
  }, []);
  return h;
}

const NAV = [
  ['rack', '#rack', 'Rack', '◫'],
  ['shelf', '#shelves', 'Shelves', '▦'],
  ['batches', '#batches', 'Batches', '☷'],
  ['history', '#history', 'History', '◷'],
  ['settings', '#settings', 'Settings', '⚙︎'],
];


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
  const hash = useHash();
  const addons = unit.addons || [];
  const route = parseRoute(hash, addons.map((a) => a.name));
  // The nav: the built-in pages, with each add-on's tab after Batches.
  const nav = NAV.flatMap((n) => (n[0] === 'batches'
    ? [n, ...addons.map((a) => ['addon:' + a.name, addonHash(a.name), a.title || a.name, '◉'])]
    : [n]));
  const navKey = route.page === 'addon' ? 'addon:' + route.name : route.page;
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

  // Alerts: what the page works out from the live state. The add-ons keep
  // their own alerts in their own tabs and report into the event log.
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
  const openDerived = derived.filter((a) => !acked[a.id]);
  const alertCount = openDerived.length;

  // What an add-on tab is handed (docs/ADDONS.md §5).
  const addonCtx = React.useMemo(() => ({
    base: BASE,
    session: session ? { username: session.name, role: session.code } : null,
    theme,
    navigate: (h) => { location.hash = String(h || '').replace(/^#?/, '#'); },
    toast: (message) => say(message),
  }), [session, theme, say]);
  const addon = route.page === 'addon' ? addons.find((a) => a.name === route.name) : null;

  const ctx = React.useMemo(() => ({
    ...unit, role, online, say, route,
    alerts: { derived, open: openDerived, acked,
      ack: (id) => setAcked((a) => ({ ...a, [id]: true })),
      ackAll: () => setAcked((a) => { const n = { ...a }; derived.forEach((x) => { n[x.id] = true; }); return n; }) },
    openSignIn: () => setShowSignIn(true),
  }), [unit, role, online, say, hash, derived, acked]); // eslint-disable-line react-hooks/exhaustive-deps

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
    if (done) say(needsReset ? 'Safety reset.' : 'Emergency stop active.');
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
          <header className="mast">
            <div className="mh">
              <div className="seal"><ForestMark size={96} /></div>
              <div className="eye"><span className="dia" aria-hidden="true"></span>Short’s Field Station · Department of Forestry<span className="dia" aria-hidden="true"></span></div>
              <h1 className="ttl"><a href="#rack">Propagation Unit · No. 01</a></h1>
            </div>
            <div className="chips">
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
          <div className="rail">
            <nav className="navs" aria-label="Sections">
              {nav.map(([k, href, label]) => <a key={k} href={href} aria-current={navKey === k ? 'page' : undefined}>{label}</a>)}
            </nav>
            <span className="statuschip" role="status" style={{ '--c': online ? (RACK_STATUS[state.rackStatus] || RACK_STATUS.Operational).lcd : 'var(--oxblood-l)' }}>
              <span className="d" aria-hidden="true"></span>{online ? state.rackStatus : 'Out of reach'}</span>
          </div>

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
            {addon && <AddonTab key={addon.name} addon={addon} url={addonModuleUrl(addon.tab)} ctx={addonCtx} />}
            {page === 'history' && <HistoryPage n={route.n} />}
            {page === 'alerts' && <AlertsPage />}
          </main>
        </div>

        <nav className="tabbar" aria-label="Sections">
          {nav.map(([k, href, label, icon]) => (
            <a key={k} href={href} aria-current={navKey === k ? 'page' : undefined}><span aria-hidden="true">{icon}</span>{label}</a>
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
        {maintAsk && <Confirm title="Resume automation" confirmLabel="Resume" body="Resume irrigation automation? Moisture triggers run again on all enabled shelves."
          onCancel={() => setMaintAsk(false)} onConfirm={async () => { if (await actions.setMaintenance(false)) say('Maintenance mode off.'); setMaintAsk(false); }} />}
        {estopAsk && <Confirm title={needsReset ? 'Reset safety' : 'Emergency stop'} body={estopBody}
          confirmLabel={needsReset ? 'Reset' : 'Stop everything'} danger={!needsReset}
          onCancel={() => setEstopAsk(false)} onConfirm={doEstop} />}
      </div>
    </UnitCtx.Provider>
  );
}
