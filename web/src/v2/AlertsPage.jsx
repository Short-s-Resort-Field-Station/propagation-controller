// Alerts: what the page works out from the live state (acknowledged here, in
// this browser, as before) and the cameras' alerts (acknowledged on the
// controller by a Grower or Steward).
import React from 'react';
import { useUnit, gate, Lock, dayClock, shelfLabel } from './ui.jsx';
import { ALERT_WORDS, cameraAddonNotice } from './CamerasPage.jsx';

export function AlertsPage() {
  const u = useUnit();
  const { alerts, svc } = u;
  const grow = gate(u.role, u.online, 'Grower');
  const [err, setErr] = React.useState('');
  const derived = alerts.derived;
  const open = alerts.open;
  const ackedHere = derived.filter((a) => alerts.acked[a.id]);
  const cam = alerts.camera;
  // Without the camera add-on there are no camera alerts to read.
  const camNotice = cameraAddonNotice(u.cameras);
  const ackCam = (a) => svc.vision.ackAlert(a.id).then(() => alerts.reloadCamera()).catch((e) => setErr(e.message || 'Could not acknowledge it.'));
  return (
    <>
      <h2 className="page">Alerts</h2>
      <p className="sub">{open.length + cam.filter((a) => !a.acked_at).length ? 'Things that need a look.' : 'Nothing needs a look right now.'}</p>

      <section className="panel" aria-labelledby="al-h" style={{ marginTop: 18 }}>
        <header><h3 id="al-h">The rack</h3>
          <button type="button" className="btn small" disabled={!open.length} onClick={alerts.ackAll}>Acknowledge all</button></header>
        {!open.length && <p className="note">No open alerts from the rack.</p>}
        {open.map((a) => (
          <div key={a.id} className={'al' + (a.tone === 'bad' ? ' bad' : '')}>
            <div className="t"><i aria-hidden="true"></i><div><b>{a.kind}</b>{a.shelf ? ' · ' + shelfLabel(a.shelf) : ''}<small>{a.text}</small></div></div>
            <button type="button" className="btn" onClick={() => alerts.ack(a.id)}>Acknowledge</button>
          </div>
        ))}
        {ackedHere.length > 0 && <p className="note">{ackedHere.length} acknowledged in this browser. {ackedHere.length === 1 ? 'It comes back' : 'They come back'} if the problem clears and returns.</p>}
        <p className="note">Acknowledging here only quiets the alert on this page. It does not change anything on the rack.</p>
      </section>

      <section className="panel" aria-labelledby="alc-h">
        <header><h3 id="alc-h">Cameras</h3><a className="btn small" href="#cameras">Open cameras</a></header>
        {camNotice ? <p className="note">{camNotice.title ? camNotice.title + '.' : camNotice.text}</p> : <>
        {u.role && !grow.ok && <Lock why={grow.why} />}
        {!u.role && <Lock why="Sign in as a Grower or Steward to acknowledge camera alerts." />}
        {err && <div className="notice bad">{err}</div>}
        {!alerts.cameraLoaded && <p className="note">Reading the camera alerts…</p>}
        {alerts.cameraLoaded && !cam.length && <p className="note">No camera alerts.</p>}
        {cam.map((a) => (
          <div key={a.id} className={'al' + (a.acked_at ? '' : ' bad')}>
            <div className="t"><i aria-hidden="true"></i><div><b>{ALERT_WORDS[a.kind] || a.kind}</b><small>{[a.message, 'since ' + dayClock(a.opened_at),
              a.acked_at ? 'acknowledged' + (a.acked_by ? ' by ' + a.acked_by : '') : ''].filter(Boolean).join(' · ')}</small></div></div>
            {!a.acked_at && <button type="button" className="btn" disabled={!grow.ok} onClick={() => ackCam(a)}>Acknowledge</button>}
          </div>
        ))}
        <p className="note">A camera alert closes by itself when the camera sees the problem is gone.</p>
        </>}
      </section>

      <p className="note">Notifications on this phone or computer are set in <a href="#settings/notify">Rack settings · Notifications</a>.</p>
    </>
  );
}
