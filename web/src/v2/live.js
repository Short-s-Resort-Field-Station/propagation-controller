// The live `unit` the v2 screens read: useUnitState for the rack, the REST
// client for everything else, the session, phone notifications, and whether
// the shelf-camera add-on is installed and answering.
import React from 'react';
import { useUnitState } from '../live/useUnitState.js';
import { getEnvSeries } from '../live/series.js';
import { api, onUnauthorized, exportUrl } from '../live/api.js';
import { vision, visionImageUrl, visionLiveUrl, findAddon } from '../live/vision.js';
import { toSession } from '../common/roles.js';
import { usePush } from '../live/usePush.js';

// How often the add-on list is read again (the controller checks each
// add-on's health every 15 s).
const ADDONS_MS = 60000;

// Every call a screen may make, in one place.
export function makeSvc() {
  return {
    ...api,
    profiles: {
      list: (speciesId) => api.speciesProfiles(speciesId).then((r) => r.profiles || []),
      save: (body) => api.createProfile(body),
      update: (id, body) => api.updateProfile(id, body),
      remove: (id) => api.removeProfile(id),
    },
    exportUrls: { batches: exportUrl('batches'), log: exportUrl('log') },
    // The shelf cameras, through the add-on's prefix (live/vision.js).
    vision,
    imageUrl: visionImageUrl,
    liveUrl: visionLiveUrl,
    // A camera count goes into the batch log the same way the Batches page writes.
    logCount: async (batchCode, count) => {
      const found = ((await api.batches()).batches || []).find((b) => b.batch_code === batchCode);
      if (!found) throw new Error('There is no batch ' + batchCode + ' to log the count to.');
      return api.logBatch(found.id, { event: 'counted', count, note: 'Counted by the shelf camera' });
    },
  };
}

// The camera add-on as the screens see it: { checked, installed, up, title }.
// checked is false until GET /addons has answered once; a failed read keeps
// what was known.
export function useCameraAddon() {
  const [st, setSt] = React.useState({ checked: false, installed: false, up: false, title: 'Cameras' });
  const load = React.useCallback(() => api.addons()
    .then((r) => {
      const a = findAddon(r);
      setSt({ checked: true, installed: !!a, up: !!(a && a.up), title: (a && a.title) || 'Cameras' });
    })
    .catch(() => setSt((s) => ({ ...s, checked: true }))), []);
  React.useEffect(() => {
    load();
    const t = setInterval(load, ADDONS_MS);
    return () => clearInterval(t);
  }, [load]);
  return React.useMemo(() => ({ ...st, reload: load }), [st, load]);
}

export function useLiveUnit() {
  const [state, actions] = useUnitState('manual_web');
  const [session, setSession] = React.useState(undefined); // undefined while loading
  const [setupRequired, setSetupRequired] = React.useState(false);
  const [signInRequest, setSignInRequest] = React.useState(0);
  const svc = React.useMemo(makeSvc, []);
  const cameras = useCameraAddon();

  React.useEffect(() => {
    api.session()
      .then((r) => { setSession(toSession(r.user)); setSetupRequired(!!r.setup_required); })
      .catch(() => setSession(null));
    // Any 401 (expired cookie, revoked account) clears the session and opens sign-in.
    return onUnauthorized(() => {
      setSession((s) => (s ? null : s));
      setSignInRequest((n) => n + 1);
    });
  }, []);

  const push = usePush(session);
  const shelvesRef = React.useRef(state.shelves);
  shelvesRef.current = state.shelves;
  // Key the chart loader on what the charts depend on, not on the shelves
  // array (new every refresh), so a slow link still finishes a load.
  const seriesKey = state.shelves.map((s) => `${s.zoneKey}:${s.sensorKey}:${s.active ? 1 : 0}:${s.lo}-${s.hi}`).join('|');
  const getSeries = React.useCallback((period) => getEnvSeries(period, shelvesRef.current), [seriesKey]); // eslint-disable-line react-hooks/exhaustive-deps

  const unit = React.useMemo(() => ({
    state, actions, session: session || null, svc, push, getSeries, signInRequest, setupRequired, cameras,
    onSignedIn: (user) => { setSession(toSession(user)); setSetupRequired(false); },
    signOut: () => { api.logout().catch(() => {}); setSession(null); },
  }), [state, actions, session, svc, push, getSeries, signInRequest, setupRequired, cameras]);
  return { unit, loading: !state.ready || session === undefined };
}
