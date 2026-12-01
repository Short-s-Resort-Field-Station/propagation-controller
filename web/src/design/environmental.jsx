// Environmental: per-shelf moisture, temperature and EC over a chosen
// period, the pump time, and the time each shelf spent in its target band.
import React from 'react';
import { EventBars } from './gauges.jsx';
import { TimeChart } from './timechart.jsx';
import { PERIODS, PERIOD_NAMES, DEFAULT_PERIOD } from '../common/time.js';

// With getSeries (the live build) the charts render the backend's readings:
// 5-minute buckets for the 24-hour view, hourly aggregates beyond. Line
// charts with a real date axis that scales with the window, the period's
// peak and low labelled, and hover for the numbers.
function MetricChart({ title, unit, color, series, y, range, fmtY, period, runs=[], now=null }){
  const tinted = series.map(s=>({ ...s, color }));
  const tgt = tinted.find(s=>s.target);
  return (
    <div className="chart-card">
      <div className="ch-h">
        <div className="ch-t"><span className="sw" style={{background:color}}></span>{title} · <span style={{textTransform:'none'}}>{unit}</span>
          {/* The live reading, right by the label. */}
          <span className="ch-now" style={{color}}>{now!=null ? <React.Fragment><small>now</small>{now}</React.Fragment> : <small>now —</small>}</span>
        </div>
        <div className="ch-leg">
          {tgt ? <span>ideal {tgt.target[0]}–{tgt.target[1]}</span> : <span>no target set</span>}
          <span>avg · dashed</span>
          <span><i style={{background:'var(--river-deep)',width:6,height:8,borderRadius:'50% 50% 50% 50% / 30% 30% 70% 70%'}}></i>watered</span>
          <span className="mono">{period}</span>
        </div>
      </div>
      <div className="cb"><TimeChart series={tinted} runs={runs} fromMs={range.fromMs} toMs={range.toMs} yMin={y[0]} yMax={y[1]} fmtY={fmtY} unit={unit==='%VWC'?'%':unit==='°F'?'°':''} h={200}/></div>
    </div>
  );
}
// Each shelf gets its own section — its three traces, nothing else's.
function ShelfSection({ ps, shelf, range, period }){
  return (
    <div className="env-shelf">
      <div className="env-shelf-h"><span className="sw" style={{background:shelf.stripe||'var(--river)'}}></span>Shelf {ps.n} · <span style={{textTransform:'none'}}>{shelf.species||''}{shelf.speciesMore && shelf.speciesMore.length ? ' +' + shelf.speciesMore.length : ''}</span></div>
      <MetricChart title="Soil Moisture" unit="%VWC" color="var(--river)" period={period} range={range} runs={ps.runs}
        series={ps.moist.series} y={ps.moist.y} fmtY={v=>v} now={shelf.probe ? shelf.moisture : null}/>
      <MetricChart title="Root Zone Temperature" unit="°F" color="var(--ochre-deep)" period={period} range={range} runs={ps.runs}
        series={ps.temp.series} y={ps.temp.y} fmtY={v=>v} now={shelf.probe && shelf.temp>0 ? shelf.temp : null}/>
      <MetricChart title="Substrate EC" unit="µS/cm" color="var(--sage-deep)" period={period} range={range} runs={ps.runs}
        series={ps.ec.series} y={ps.ec.y} fmtY={v=>Math.round(v)} now={shelf.probe && shelf.ec!=null ? shelf.ec : null}/>
    </div>
  );
}

export function EnvironmentalTab({ getSeries, shelves=[] }){
  const [period, setPeriod] = React.useState(DEFAULT_PERIOD);
  // { data } once loaded, { error } if the read failed, null while loading.
  const [live, setLive] = React.useState(null);
  // One shelf at a time: each shelf is its own sub-page.
  const [shelfN, setShelfN] = React.useState(null);
  // Picking a period, even the current one, reads it again.
  const [attempt, setAttempt] = React.useState(0);
  React.useEffect(()=>{
    let alive = true;
    getSeries(period).then(d=>{ if(alive) setLive({ data:d }); })
      .catch(e=>{ if(alive) setLive({ error:e.message || 'no reply' }); });
    return ()=>{ alive = false; };
  }, [period, getSeries, attempt]);

  const data = live && live.data ? live.data : null;
  const perShelf = data && data.perShelf ? data.perShelf : [];
  // A failed read is said as such, never drawn as an empty window.
  const failed = !!(live && live.error) || !!(data && data.errors && !perShelf.length);
  const curN = perShelf.some(ps=>ps.n===shelfN) ? shelfN : (perShelf[0] ? perShelf[0].n : null);
  const range = data && data.range ? data.range : { fromMs: Date.now()-PERIODS[period].hours*3600e3, toMs: Date.now() };
  // An unloaded tab draws empty bars rather than invented pump time.
  const waterEvents = data ? data.water : new Array(14).fill(0);
  return (
    <div>
      <div className="db-h">
        <div className="ttl">Environmental Monitoring</div>
        <div className="env-controls">
          {perShelf.length>1 && (
            <div className="seg">
              {perShelf.map(ps=>(
                <button key={ps.n} className={ps.n===curN?'on':''} onClick={()=>setShelfN(ps.n)}>Shelf {ps.n}</button>
              ))}
            </div>
          )}
          <div className="seg">
            {PERIOD_NAMES.map(p=>(
              <button key={p} className={p===period?'on':''} onClick={()=>{ setPeriod(p); setAttempt(n=>n+1); }}>{p}</button>
            ))}
          </div>
        </div>
      </div>

      {perShelf.filter(ps=>ps.n===curN).map(ps=>(
        <ShelfSection key={ps.n} ps={ps} shelf={shelves.find(x=>x.n===ps.n)||{}} range={range} period={period}/>
      ))}
      {!perShelf.length &&
        <div className="chart-card"><div className="cb" style={{fontFamily:'Newsreader',fontStyle:'italic',color:'var(--char)',padding:'26px 0',textAlign:'center'}}>{failed
          ? 'Could not load the readings for this window from the controller. Choose the period again to retry.'
          : 'No readings yet for this window — each assigned shelf gets its own section here.'}</div></div>}

      <div className="chart-card">
        <div className="ch-h">
          <div className="ch-t"><span className="sw" style={{background:'var(--river-deep)'}}></span>Watering · minutes of pump time</div>
          <div className="ch-leg"><span className="mono">{period}</span></div>
        </div>
        <div className="cb"><EventBars data={waterEvents} color="var(--river-deep)"/></div>
      </div>

      {/* EC and temperature time in target: the share of hourly readings
          inside each shelf's band over the period (monitoring only). */}
      {data && data.adherence && data.adherence.length>0 && (
        <div className="chart-card">
          <div className="ch-h">
            <div className="ch-t"><span className="sw" style={{background:'var(--sage-deep)'}}></span>Target Adherence · time in happy-band</div>
            <div className="ch-leg"><span className="mono">{period}</span></div>
          </div>
          <div className="cb">
            <div style={{display:'grid',gridTemplateColumns:'1fr 1.4fr 1.4fr',gap:'8px 18px',fontFamily:'"JetBrains Mono",monospace',fontSize:11,alignItems:'baseline'}}>
              <div style={{fontSize:9,letterSpacing:'0.14em',textTransform:'uppercase',color:'var(--char)'}}>Shelf</div>
              <div style={{fontSize:9,letterSpacing:'0.14em',textTransform:'uppercase',color:'var(--char)'}}>Substrate EC</div>
              <div style={{fontSize:9,letterSpacing:'0.14em',textTransform:'uppercase',color:'var(--char)'}}>Root Zone Temp</div>
              {data.adherence.map(a=>(
                <React.Fragment key={a.n}>
                  <div>Shelf {a.n}</div>
                  <div>{a.ec
                    ? <span><b style={{fontFamily:'Zilla Slab',fontWeight:900,fontSize:15}}>{a.ec.pct}%</b> in {a.ecBand[0]}–{a.ecBand[1]} µS/cm <span style={{color:'var(--char)'}}>· {a.ec.n}h</span></span>
                    : <span style={{color:'var(--char)'}}>{a.ecBand?'awaiting data':'no band set'}</span>}</div>
                  <div>{a.temp
                    ? <span><b style={{fontFamily:'Zilla Slab',fontWeight:900,fontSize:15}}>{a.temp.pct}%</b> in {a.tempBand[0]}–{a.tempBand[1]}°F <span style={{color:'var(--char)'}}>· {a.temp.n}h</span></span>
                    : <span style={{color:'var(--char)'}}>{a.tempBand?'awaiting data':'no band set'}</span>}</div>
                </React.Fragment>
              ))}
            </div>
            <div style={{fontFamily:'Newsreader',fontStyle:'italic',color:'var(--char)',fontSize:13,marginTop:14,lineHeight:1.5}}>
              Share of hourly readings inside each shelf's target band over the selected period — for historical cross-checking against plant health. Monitoring only; the unit senses substrate EC &amp; root zone temperature but doesn't control them. Each shelf is scored against its own probe.
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
