// Alerts: what the page works out from the live state, acknowledged here in
// this browser, as before. An add-on keeps its own alerts in its own tab.
import React from 'react';
import { useUnit, shelfLabel } from './ui.jsx';

export function AlertsPage() {
  const u = useUnit();
  const { alerts } = u;
  const derived = alerts.derived;
  const open = alerts.open;
  const ackedHere = derived.filter((a) => alerts.acked[a.id]);
  return (
    <>
      <h2 className="page">Alerts</h2>
      <p className="sub">{open.length ? 'Things that need a look.' : 'Nothing needs a look right now.'}</p>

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

      <p className="note">Notifications on this phone or computer are set in <a href="#settings/notify">Rack settings · Notifications</a>.</p>
    </>
  );
}
