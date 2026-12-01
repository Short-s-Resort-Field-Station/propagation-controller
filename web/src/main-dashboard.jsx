// The paper control center, served at "/". This file only wires: the live
// state and bridges come from src/live, the screens from src/design.
import React from 'react';
import ReactDOM from 'react-dom/client';
import './design/pgui.css';
import './design/console.css';
import { Dashboard } from './design/dashboard.jsx';
import { SetupModal, OperatorsModal } from './design/auth.jsx';
import { useUnitState } from './live/useUnitState.js';
import { usePush } from './live/usePush.js';
import { getEnvSeries } from './live/series.js';
import { api, onUnauthorized } from './live/api.js';
import { buildAlerts, pruneAcks } from './live/alerts.js';
import { shelfOptions, makeBatchStore, profiles, accounts, loadHistory, loadBox, addonHost } from './live/bridges.js';
import { toSession, accessFor } from './common/roles.js';

function App() {
  const [state, actions] = useUnitState('manual_web');
  const [session, setSession] = React.useState(undefined); // undefined = loading
  const [setupRequired, setSetupRequired] = React.useState(false);
  const [showOperators, setShowOperators] = React.useState(false);
  const [acked, setAcked] = React.useState({});
  const [signInRequest, setSignInRequest] = React.useState(0);

  React.useEffect(() => {
    api.session()
      .then((r) => { setSession(toSession(r.user)); setSetupRequired(r.setup_required); })
      .catch(() => setSession(null));
    // Any 401 (expired cookie, revoked account) clears the session and
    // reopens sign-in; the toast carries the backend's message.
    return onUnauthorized(() => {
      setSession((s) => (s ? null : s));
      setSignInRequest((n) => n + 1);
    });
  }, []);

  // Add-ons with a tab (docs/ADDONS.md §2). Re-read every 30 s so a tab
  // follows its add-on going down and coming back.
  const [addons, setAddons] = React.useState([]);
  React.useEffect(() => {
    let live = true;
    const load = () => addonHost.list().then((list) => { if (live) setAddons(list); });
    load();
    const t = setInterval(load, 30000);
    return () => { live = false; clearInterval(t); };
  }, []);

  const signOut = () => { api.logout().catch(() => {}); setSession(null); };
  const canConfigure = accessFor(session).canConfigure;
  const push = usePush(session);
  const authBridge = React.useMemo(() => ({
    accounts,
    canConfigure,
    openOperators: () => setShowOperators(true),
  }), [canConfigure]);

  const allAlerts = buildAlerts(state);
  const alerts = allAlerts.filter((a) => !acked[a.id]);
  // An acknowledgement covers the alert that was showing; once that
  // condition clears it is forgotten (pruneAcks).
  const liveIds = allAlerts.map((a) => a.id).sort().join(',');
  React.useEffect(() => { setAcked((a) => pruneAcks(a, liveIds.split(','))); }, [liveIds]);

  // The stores change only when the shelf list does, not on every refresh.
  const shelfKey = state.shelves.map((s) => s.zoneKey + ':' + s.n).join(',');
  const options = React.useMemo(() => shelfOptions(state.shelves), [shelfKey]);
  const stores = React.useMemo(() => ({
    batches: makeBatchStore(options), profiles, loadBox,
  }), [options]);
  // Key the charts on what they depend on, not on the shelves array (new
  // every refresh): otherwise each refresh restarts the series reads and on a
  // slow link the Environmental tab never renders.
  const shelvesRef = React.useRef(state.shelves);
  shelvesRef.current = state.shelves;
  const seriesKey = state.shelves.map((s) => `${s.zoneKey}:${s.sensorKey}:${s.active ? 1 : 0}:${s.lo}-${s.hi}`).join('|');
  const getSeries = React.useCallback((period) => getEnvSeries(period, shelvesRef.current), [seriesKey]);

  if (!state.ready || session === undefined) {
    return (
      <div style={{ fontFamily: 'JetBrains Mono, monospace', padding: 40, color: '#D3CCB3',
        background: '#2E4A46', minHeight: '100vh', letterSpacing: '0.1em' }}>
        CONNECTING TO PROPAGATION UNIT 01…
      </div>
    );
  }

  if (setupRequired) {
    return (
      <div className="live-db">
        <SetupModal accounts={accounts} onDone={(user) => { setSession(user); setSetupRequired(false); }} />
      </div>
    );
  }

  return (
    <div className="live-db">
      <Dashboard
        unit={state}
        actions={actions}
        alerts={alerts}
        onAck={(id) => setAcked((a) => ({ ...a, [id]: true }))}
        onAckAll={() => setAcked((a) => {
          const n = { ...a };
          alerts.forEach((x) => { n[x.id] = true; });
          return n;
        })}
        session={session}
        onSignIn={setSession}
        onSignOut={signOut}
        signInRequest={signInRequest}
        auth={authBridge}
        push={push}
        getSeries={getSeries}
        loadHistory={loadHistory}
        stores={stores}
        addons={addons}
        addonHost={addonHost}
      />
      {showOperators && <OperatorsModal accounts={accounts} onClose={() => setShowOperators(false)}
        selfName={session ? session.name : ''} />}
    </div>
  );
}

document.body.classList.add('console');
document.body.style.background = '#2E4A46';
document.body.style.margin = '0';
ReactDOM.createRoot(document.getElementById('root')).render(<App />);
