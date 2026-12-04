// The live `unit` the v2 screens read: useUnitState for the rack, the REST
// client for everything else, the session, and phone notifications.
import React from 'react';
import { useUnitState } from '../live/useUnitState.js';
import { getEnvSeries } from '../live/series.js';
import { api, onUnauthorized, exportUrl, visionImageUrl, visionLiveUrl } from '../live/api.js';
import { toDesignSession } from '../live/auth-ui.jsx';
import { usePush } from '../live/push-ui.jsx';

// Every call a screen may make, in one place.
export function makeSvc() {
  return {
    ...api,
    profiles: {
      list: (speciesId) => api.speciesProfiles(speciesId).then((r) => r.profiles || []),
      save: (body) => api.createProfile(body),
      update: (id, body) => api.updateProfile(id, body),
      remove: (id) => api.deleteProfile(id),
    },
    exportUrls: { batches: exportUrl('batches'), log: exportUrl('log') },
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

export function useLiveUnit() {
  const [state, actions] = useUnitState('manual_web');
  const [session, setSession] = React.useState(undefined); // undefined while loading
  const [setupRequired, setSetupRequired] = React.useState(false);
  const [signInRequest, setSignInRequest] = React.useState(0);
  const svc = React.useMemo(makeSvc, []);

  React.useEffect(() => {
    api.session()
      .then((r) => { setSession(toDesignSession(r.user)); setSetupRequired(!!r.setup_required); })
      .catch(() => setSession(null));
    // Any 401 (expired cookie, revoked account) clears the session and opens sign-in.
    onUnauthorized(() => {
      setSession((s) => (s ? null : s));
      setSignInRequest((n) => n + 1);
    });
    return () => onUnauthorized(null);
  }, []);

  const push = usePush(session);
  const shelvesRef = React.useRef(state.shelves);
  shelvesRef.current = state.shelves;
  // Key the chart loader on what the charts depend on, not on the shelves
  // array (new every refresh), so a slow link still finishes a load.
  const seriesKey = state.shelves.map((s) => `${s.zoneKey}:${s.sensorKey}:${s.active ? 1 : 0}:${s.lo}-${s.hi}`).join('|');
  const getSeries = React.useCallback((period) => getEnvSeries(period, shelvesRef.current), [seriesKey]); // eslint-disable-line react-hooks/exhaustive-deps

  const unit = React.useMemo(() => ({
    state, actions, session: session || null, svc, push, getSeries, signInRequest, setupRequired,
    onSignedIn: (user) => { setSession(toDesignSession(user)); setSetupRequired(false); },
    signOut: () => { api.logout().catch(() => {}); setSession(null); },
  }), [state, actions, session, svc, push, getSeries, signInRequest, setupRequired]);
  return { unit, loading: !state.ready || session === undefined };
}
