// History: each shelf's soil, root temperature and EC over a window, with
// waterings marked, the minutes of pump time, time in range, and the unit's
// event log in plain words with a CSV export.
import React from 'react';
import { TimeChart } from './timechart.jsx';
import { useUnit, Seg, shelfLabel } from './ui.jsx';
import { describeEvent, whenLabel } from './events.js';

const PERIODS = [['24 Hours', '24 h', 24], ['7 Days', '7 days', 168], ['30 Days', '30 days', 720], ['Season', 'Season', 2160]];

function MetricChart({ title, unit, color, block, range, runs, now, fmtY }) {
  const series = block.series.map((x) => ({ ...x, color }));
  const tgt = series.find((x) => x.target);
  return (
    <div className="chartbox" style={{ marginTop: 14 }}>
      <div className="chart-h">
        <b>{title}</b>
        <span className="now">now<b>{now != null ? now : '–'}{now != null ? unit : ''}</b></span>
      </div>
      <div className="legend"><span>{tgt ? `target ${tgt.target[0]}–${tgt.target[1]}${unit}` : 'no target set'}</span><span>dashed line: average</span><span>drop: a watering</span></div>
      <TimeChart series={series} runs={runs} fromMs={range.fromMs} toMs={range.toMs} yMin={block.y[0]} yMax={block.y[1]} fmtY={fmtY} unit={unit} h={200} />
    </div>
  );
}

function Bars({ data, hours }) {
  const max = Math.max(1, ...data);
  const step = hours / data.length;
  const lab = (i) => { const h = step * (data.length - i); return h >= 48 ? Math.round(h / 24) + ' d ago' : Math.round(h) + ' h ago'; };
  return (
    <>
      <div className="bars" role="img" aria-label={`Minutes of pump time in ${data.length} slices: ${data.join(', ')}`}>
        {data.map((v, i) => <div key={i} className={v ? '' : 'zero'} style={{ height: Math.max(2, (v / max) * 100) + '%' }}>{v ? <span>{v}</span> : null}</div>)}
      </div>
      <div className="scale"><span>{lab(0)}</span><span>now</span></div>
    </>
  );
}

function Charts({ n }) {
  const u = useUnit();
  const { state } = u;
  const [period, setPeriod] = React.useState('7 Days');
  const [data, setData] = React.useState(null);
  const [loading, setLoading] = React.useState(true);
  const [pick, setPick] = React.useState(n);
  React.useEffect(() => { if (n) setPick(n); }, [n]);
  React.useEffect(() => {
    let alive = true;
    setLoading(true);
    u.getSeries(period).then((d) => { if (alive) { setData(d); setLoading(false); } }).catch(() => { if (alive) { setData(null); setLoading(false); } });
    return () => { alive = false; };
  }, [period, u.getSeries]); // eslint-disable-line react-hooks/exhaustive-deps
  const per = (data && data.perShelf) || [];
  const cur = per.find((p) => p.n === pick) || per[0];
  const shelf = cur ? state.shelves.find((s) => s.n === cur.n) || {} : {};
  const hours = (PERIODS.find((p) => p[0] === period) || PERIODS[1])[2];
  const adh = (data && data.adherence) || [];
  return (
    <section className="panel" aria-labelledby="ch-h">
      <header><h3 id="ch-h">Shelf charts</h3><Seg label="Time window" value={period} onChange={setPeriod} options={PERIODS.map(([k, l]) => [k, l])} /></header>
      {per.length > 1 && <div style={{ marginBottom: 6 }}><Seg label="Shelf" value={cur && cur.n} onChange={(x) => { setPick(x); }} options={per.map((p) => [p.n, shelfLabel(p.n)])} /></div>}
      {loading && !data && <p className="note">Reading the charts…</p>}
      {!loading && !cur && <p className="note">No readings yet for this window. Each planted shelf gets its own charts here.</p>}
      {cur && (
        <>
          <p className="note">{shelfLabel(cur.n)} · {shelf.species || ''}{shelf.speciesMore && shelf.speciesMore.length ? ` + ${shelf.speciesMore.length} more` : ''}</p>
          <MetricChart title="Soil moisture" unit="%" color="var(--water)" block={cur.moist} range={data.range} runs={cur.runs} fmtY={(v) => v} now={shelf.probe ? shelf.moisture : null} />
          <MetricChart title="Root temperature" unit="°F" color="var(--sun)" block={cur.temp} range={data.range} runs={cur.runs} fmtY={(v) => v} now={shelf.probe && shelf.temp > 0 ? shelf.temp : null} />
          <MetricChart title="Salts in the soil (EC)" unit=" µS/cm" color="var(--ok)" block={cur.ec} range={data.range} runs={cur.runs} fmtY={(v) => Math.round(v)} now={shelf.probe && shelf.ec != null ? shelf.ec : null} />
        </>
      )}
      {data && (
        <div style={{ marginTop: 22 }}>
          <div className="chart-h"><b>Watering: minutes of pump time, whole rack</b></div>
          <Bars data={data.water || []} hours={hours} />
        </div>
      )}
      {adh.length > 0 && (
        <div style={{ marginTop: 22, overflowX: 'auto' }}>
          <div className="chart-h"><b>Time in range</b></div>
          <table className="adh">
            <thead><tr><th>Shelf</th><th>Salts (EC)</th><th>Root temperature</th></tr></thead>
            <tbody>{adh.map((a) => (
              <tr key={a.n}><td>{shelfLabel(a.n)}</td>
                <td>{a.ec ? <><b>{a.ec.pct}%</b> in {a.ecBand[0]}–{a.ecBand[1]} µS/cm <span className="dim">· {a.ec.n} readings</span></> : <span className="dim">{a.ecBand ? 'waiting for data' : 'no range set'}</span>}</td>
                <td>{a.temp ? <><b>{a.temp.pct}%</b> in {a.tempBand[0]}–{a.tempBand[1]}°F <span className="dim">· {a.temp.n} readings</span></> : <span className="dim">{a.tempBand ? 'waiting for data' : 'no range set'}</span>}</td></tr>
            ))}</tbody>
          </table>
          <p className="note">The share of readings inside each shelf's comfort range over this window. For watching only; the rack does not heat or feed.</p>
        </div>
      )}
    </section>
  );
}

function EventHistory() {
  const { svc } = useUnit();
  const [range, setRange] = React.useState('7 Days');
  const [rows, setRows] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [open, setOpen] = React.useState({});
  React.useEffect(() => {
    let on = true;
    setRows(null); setErr('');
    const hours = (PERIODS.find((p) => p[0] === range) || PERIODS[1])[2];
    svc.eventsSince(new Date(Date.now() - hours * 3600e3).toISOString(), 500)
      .then((r) => { if (on) setRows((r && r.events) || []); })
      .catch((e) => { if (on) { setRows([]); setErr((e && e.message) || 'Could not read the event log.'); } });
    return () => { on = false; };
  }, [range, svc]);
  const list = rows || [];
  const q = (v) => '"' + String(v == null ? '' : v).replace(/"/g, '""') + '"';
  const csv = 'timestamp,what happened,type,who,level,controller message\n' + list.map((e) => [q(e.occurred_at), q(describeEvent(e).text), q(e.event_type), q(e.actor || ''), q(e.level), q(e.message)].join(',')).join('\n');
  const href = 'data:text/csv;charset=utf-8,' + encodeURIComponent(csv);
  return (
    <section className="panel" aria-labelledby="ev-h">
      <header><h3 id="ev-h">What the rack did</h3><span className="m">{rows === null ? 'Reading…' : list.length + (list.length === 1 ? ' event' : ' events')}</span></header>
      <div className="toolbar" style={{ marginTop: 0 }}>
        <Seg label="Event window" value={range} onChange={setRange} options={PERIODS.map(([k, l]) => [k, l])} />
        <a className="btn grow" href={href} download={`propagation-unit-01-history-${range.replace(/\s/g, '').toLowerCase()}.csv`} aria-disabled={!list.length}>Export CSV</a>
      </div>
      {err && <div className="notice bad">{err}</div>}
      {rows && !err && !list.length && <p className="note">Nothing was logged in this window.</p>}
      <div>
        {list.map((e, i) => {
          const d = describeEvent(e);
          const k = e.id || i;
          return (
            <div key={k} className={'hs-row ' + d.tone}>
              <time dateTime={e.occurred_at}>{whenLabel(e.occurred_at)}</time>
              <div className="t"><i aria-hidden="true"></i><div>{d.text} <button type="button" className="linkish" aria-expanded={!!open[k]} onClick={() => setOpen((o) => ({ ...o, [k]: !o[k] }))}>{open[k] ? 'hide details' : 'details'}</button>
                {open[k] && <div className="raw" style={{ font: '12px/1.5 "JetBrains Mono", monospace', color: 'var(--dim)', marginTop: 4, overflowWrap: 'anywhere' }}>{e.message}<br />{e.event_type}{e.actor ? ' · ' + e.actor : ''} · {e.level}</div>}</div></div>
            </div>
          );
        })}
      </div>
      <p className="note">{list.length >= 500 ? 'Showing the newest 500 events in this window, from the unit’s own log.' : 'From the unit’s own event log, newest first.'}</p>
    </section>
  );
}

export function HistoryPage({ n }) {
  return (
    <>
      <h2 className="page">History</h2>
      <p className="sub">Each shelf over time, and everything the rack logged.</p>
      <div style={{ marginTop: 18 }}><Charts n={n} /></div>
      <EventHistory />
    </>
  );
}
