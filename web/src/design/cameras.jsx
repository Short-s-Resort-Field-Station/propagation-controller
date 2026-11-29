// Cameras tab (2026-11-21; live views 2026-11-28): a live view and a record of
// pictures of each shelf, what the camera counts in
// it, and the alerts raised from those counts. A camera box on the network
// takes the pictures and posts them to the controller; this tab only reads the
// controller. Anyone can look. A Grower can ask for a picture, acknowledge an
// alert and log a camera count to a batch. A Steward sets up cameras, tray
// layouts, alert thresholds and camera boxes. Every camera setting lives here
// and nowhere else.
//
// `store` is the live API (see main-dashboard.jsx). Without it (design
// preview) the tab says so.
import React from 'react';

const pad = (n) => String(n).padStart(2, '0');
const clock = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : pad(d.getHours()) + ':' + pad(d.getMinutes()); };
const dayAndClock = (iso) => {
  const d = new Date(iso); if (isNaN(d)) return '';
  const today = new Date(); const same = d.toDateString() === today.toDateString();
  return (same ? '' : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ' ') + clock(iso);
};
function ago(iso) {
  const d = new Date(iso); if (isNaN(d)) return '';
  const m = Math.max(0, Math.round((Date.now() - d.getTime()) / 60000));
  if (m < 1) return 'just now';
  if (m < 90) return m + ' min ago';
  if (m < 48 * 60) return Math.round(m / 60) + ' h ago';
  return Math.round(m / 1440) + ' days ago';
}
const intIn = (v, lo, hi, dflt) => { const n = parseInt(v, 10); return isNaN(n) ? dflt : Math.min(hi, Math.max(lo, n)); };
const ALERT_WORDS = { plants_lost: 'Fewer plants', green_drop: 'Less green', camera_silent: 'Camera silent' };

function Field({ k, children, wide }) {
  return <label className={'bt-field' + (wide ? ' wide' : '')}><span className="fx-k">{k}</span>{children}</label>;
}

// ---- plant boxes ----------------------------------------------------------------

// Austin, 2026-11-28: "I would like to see the AI overlay that identifies each
// plant. Can I have a UI where I can correct the ai?" The camera box finds
// plants by leaf colour and sends one box per plant; boxes are fractions of
// the picture, drawn here on an SVG laid over it. Signed-in only.
//
// Editing: tap a box to reject it (tap again to keep it), drag on the picture
// to draw a plant the camera missed. Saving keeps the corrected list for that
// picture; corrected pictures are kept for good to train a better finder.

const MIN_BOX = 0.015; // a drawn box smaller than this share of the picture is a stray tap

// Species on a shelf get fixed colours (first, second); unsure is white.
const shortName = (n) => {
  const w = String(n || '').trim().split(/\s+/).filter(Boolean);
  if (!w.length) return '?';
  return w.length > 1 ? w.map((x) => x[0]).join('').toUpperCase() : w[0].slice(0, 2).toUpperCase();
};
const speciesClass = (name, cands) => {
  const i = (cands || []).findIndex((c) => c.name === name);
  return i === 0 ? 'sp0' : i === 1 ? 'sp1' : 'unsure';
};

function PlantLayer({ plants, labels, editing, onToggle, onDraw }) {
  const svg = React.useRef(null);
  const [drag, setDrag] = React.useState(null); // {x0,y0,x1,y1} while drawing
  const at = (e) => {
    const r = svg.current.getBoundingClientRect();
    return [Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)), Math.min(1, Math.max(0, (e.clientY - r.top) / r.height))];
  };
  const down = (e) => {
    if (!editing) return;
    e.preventDefault();
    svg.current.setPointerCapture(e.pointerId);
    const [x, y] = at(e); setDrag({ x0: x, y0: y, x1: x, y1: y });
  };
  const move = (e) => { if (drag) { const [x, y] = at(e); setDrag({ ...drag, x1: x, y1: y }); } };
  const up = () => {
    if (!drag) return;
    const b = { x: Math.min(drag.x0, drag.x1), y: Math.min(drag.y0, drag.y1), w: Math.abs(drag.x1 - drag.x0), h: Math.abs(drag.y1 - drag.y0) };
    setDrag(null);
    if (b.w >= MIN_BOX && b.h >= MIN_BOX) onDraw(b);
  };
  return (
    <svg ref={svg} className={'cm-plants' + (editing ? ' editing' : '')} viewBox="0 0 1 1" preserveAspectRatio="none"
      onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={() => setDrag(null)}>
      {plants.map((p, i) => (
        <rect key={i} x={p.x} y={p.y} width={p.w} height={p.h} vectorEffect="non-scaling-stroke"
          className={'cm-box ' + ((labels && labels[i] && labels[i].cls) || (p.kind === 'pink' ? 'pink' : 'green'))}
          onPointerDown={editing ? (e) => { e.stopPropagation(); onToggle(i); } : undefined}/>
      ))}
      {drag && <rect x={Math.min(drag.x0, drag.x1)} y={Math.min(drag.y0, drag.y1)} width={Math.abs(drag.x1 - drag.x0)}
        height={Math.abs(drag.y1 - drag.y0)} className="cm-box added" vectorEffect="non-scaling-stroke"/>}
    </svg>
  );
}

// Labels sit in HTML over the picture (SVG text would stretch with it).
function PlantLabels({ plants, labels }) {
  return (
    <div className="cm-labels" aria-hidden="true">
      {plants.map((p, i) => labels && labels[i] ? (
        <span key={i} className={'cm-tag ' + labels[i].cls} style={{ left: (p.x * 100) + '%', top: (p.y * 100) + '%' }} title={labels[i].title}>{labels[i].text}</span>
      ) : null)}
    </div>
  );
}

// labelsFor: what each box says and its colour, from the controller's names
// (not editing) or the working list (editing).
function labelsFor(list, names, cands, editing) {
  return list.map((p, i) => {
    if (editing) {
      if (p.state === 'rejected') return { text: '✕', cls: 'rejected', title: 'not a plant' };
      const name = p.species || p.autoName || '';
      return { text: name ? shortName(name) + (p.species ? '' : '?') : '?', cls: speciesClass(name, cands) + (p.species ? ' named' : ''), title: name || 'unsure' };
    }
    const n = names && names[i];
    if (!n) return null;
    const sick = n.health && n.health !== 'healthy' && n.health !== 'unclear';
    return { text: (n.species ? shortName(n.species) : '?') + (sick ? ' !' : ''),
      cls: speciesClass(n.species, cands) + (n.why === 'named by a person' ? ' named' : '') + (sick ? ' sick' : ''),
      title: [n.species || 'unsure', n.why, n.health, n.note].filter(Boolean).join(' · ') };
  });
}

// The key under a picture: which colour and letters mean which species.
function SpeciesKey({ cands, tally, total }) {
  if (!cands || !cands.length) return <div className="ctrl-note">No species are recorded for this shelf, so the camera cannot name its plants. Assign them on Shelf Management.</div>;
  return (
    <div className="cm-key">
      {cands.map((c, i) => (
        <span key={c.name} className={'cm-keyitem sp' + i}><i></i>{shortName(c.name)} · {c.name}{tally ? ' · ' + (tally[c.name] || 0) : ''}</span>
      ))}
      <span className="cm-keyitem unsure"><i></i>? · unsure{tally ? ' · ' + (tally[''] || 0) : ''}</span>
      {typeof total === 'number' ? <span className="cm-keyitem total">{total} {total === 1 ? 'plant' : 'plants'}</span> : null}
    </div>
  );
}

// ---- water response --------------------------------------------------------------

const hm = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes()); };

// WaterChart: leaf cover (the camera's measure of the plants) and soil
// moisture over the last two days, with waterings as bands. From above a
// wilting plant's leaf cover shrinks and recovers after a soak.
function WaterChart({ data }) {
  const W = 640, H = 150, L = 34, R = 34, T = 8, B = 20;
  const now = Date.now(), from = now - data.hours * 3600e3;
  const x = (t) => L + (W - L - R) * ((new Date(t).getTime() - from) / (now - from));
  const ms = data.measures || [], mo = data.moisture || [];
  const leafMax = Math.max(1, ...ms.map((m) => m.leaf_pct)) * 1.15;
  const yl = (v) => T + (H - T - B) * (1 - v / leafMax);
  const ym = (v) => T + (H - T - B) * (1 - v / 100);
  const path = (pts) => pts.map((p, i) => (i ? 'L' : 'M') + p[0].toFixed(1) + ' ' + p[1].toFixed(1)).join(' ');
  const ticks = [];
  for (let h = Math.ceil(data.hours / 12) * 12; h >= 0; h -= 12) ticks.push(now - h * 3600e3);
  return (
    <svg className="cm-water" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Leaf cover and soil moisture over time, with waterings">
      {(data.waterings || []).map((w, i) => {
        const x0 = Math.max(L, x(w.started_at)), x1 = Math.min(W - R, x(w.ended_at || new Date().toISOString()));
        return <rect key={i} className="wband" x={x0} y={T} width={Math.max(2, x1 - x0)} height={H - T - B}/>;
      })}
      <line className="axis" x1={L} y1={H - B} x2={W - R} y2={H - B}/>
      {ticks.map((t) => <text key={t} className="tick" x={x(t)} y={H - 6} textAnchor="middle">{pad(new Date(t).getHours())}:00</text>)}
      <text className="tick leaf" x={4} y={T + 8}>{leafMax.toFixed(0)}%</text>
      <text className="tick moist" x={W - 4} y={T + 8} textAnchor="end">100%</text>
      {mo.length > 1 && <path className="moist" d={path(mo.map((p) => [x(p.at), ym(p.avg)]))}/>}
      {ms.length > 1 && <path className="leaf" d={path(ms.map((m) => [x(m.at), yl(m.leaf_pct)]))}/>}
      {ms.length === 1 && <circle className="leafdot" cx={x(ms[0].at)} cy={yl(ms[0].leaf_pct)} r="3"/>}
    </svg>
  );
}

// AiPanel: what the vision model made of a still. Signed-in only.
const HEALTH_WORDS = { wilting: 'wilting', yellowing: 'yellowing', browning: 'browning', damaged: 'damaged', dead: 'dead' };
function AiPanel({ ai, names, canAsk, onAsk, asking }) {
  if (!ai) return null;
  if (!ai.available && !ai.result) {
    return <div className="cm-ai"><span className="fx-k">Vision model</span><div className="ctrl-note">No vision model key is installed on the controller, so stills are read by the colour finder only.</div></div>;
  }
  const r = ai.result;
  const flagged = (names || []).map((n, i) => ({ n, i })).filter(({ n }) => HEALTH_WORDS[n.health]);
  return (
    <div className="cm-ai">
      <div className="cm-aihd"><span className="fx-k">Vision model{ai.model ? ' · ' + ai.model : ''}</span>
        <span className="cm-count">{ai.running || asking ? 'Reading the picture…' : ai.at ? 'read ' + hm(ai.at) + (ai.cost_usd ? ' · $' + ai.cost_usd.toFixed(3) : '') : 'not read yet'}</span></div>
      {ai.error && <div className="ro-note">The vision model could not read this still: {ai.error}</div>}
      {r && <p className="cm-aisum">{r.summary}</p>}
      {r && r.concerns && r.concerns.length > 0 && (
        <ul className="cm-aiconcerns">{r.concerns.map((c, i) => <li key={i}>{c}</li>)}</ul>
      )}
      {flagged.length > 0 && (
        <div className="cm-aiflags">{flagged.map(({ n, i }) => (
          <span key={i} className="cm-aiflag">#{i + 1} {n.species || 'unsure'} · {n.health}{n.note ? ' · ' + n.note : ''}</span>
        ))}</div>
      )}
      {r && (r.missed_plants > 0 || (r.not_plant_boxes || []).length > 0) && (
        <div className="ctrl-note">{r.missed_plants > 0 ? 'It sees ' + r.missed_plants + ' plant' + (r.missed_plants === 1 ? '' : 's') + ' with no box. ' : ''}
          {(r.not_plant_boxes || []).length > 0 ? 'Boxes it says are not plants: ' + r.not_plant_boxes.map((n) => '#' + n).join(', ') + '.' : ''}</div>
      )}
      {canAsk && ai.available && <div className="cm-acts"><button className="fx-btn" disabled={ai.running || asking} onClick={onAsk}>{ai.at ? 'Ask the vision model again' : 'Ask the vision model'}</button></div>}
    </div>
  );
}

function WaterPanel({ cam, store }) {
  const [data, setData] = React.useState(null);
  const [err, setErr] = React.useState('');
  React.useEffect(() => {
    let live = true;
    const load = () => store.water(cam.camera_key, 48).then((r) => { if (live) { setData(r); setErr(''); } })
      .catch((e) => { if (live) setErr((e && e.message) || 'Could not read the water record.'); });
    load();
    const t = setInterval(load, 120000);
    return () => { live = false; clearInterval(t); };
  }, [cam.camera_key, store]);
  if (err) return <div className="ctrl-note">{err}</div>;
  if (!data) return null;
  const resps = (data.responses || []).slice(-3).reverse();
  const last = (data.measures || [])[data.measures.length - 1];
  const moist = (data.moisture || [])[data.moisture.length - 1];
  return (
    <div className="cm-waterbox">
      <div className="cm-waterhd"><span className="fx-k">Water response · last 48 h</span>
        <span className="cm-legend"><i className="leaf"></i>leaf cover{last ? ' ' + last.leaf_pct.toFixed(1) + '%' : ''} <i className="moist"></i>soil moisture{moist ? ' ' + moist.avg.toFixed(0) + '%' : ''} <i className="wband"></i>watering</span></div>
      <WaterChart data={data}/>
      {(data.measures || []).length === 0 && <div className="ctrl-note">No leaf measurements yet. The camera measures every 10 minutes while the lights are on.</div>}
      {resps.map((r) => (
        <div key={r.started_at} className="cm-resp">
          <b>{hm(r.started_at)}</b> · {r.minutes} min soak
          {r.moisture_before != null && r.moisture_after != null ? <> · moisture {r.moisture_before.toFixed(0)}→{r.moisture_after.toFixed(0)}%</> : null}
          {r.leaf_change_pct != null
            ? <> · leaf cover {r.leaf_before.toFixed(1)}→{r.leaf_after.toFixed(1)}% (<span className={r.leaf_change_pct >= 0 ? 'up' : 'down'}>{r.leaf_change_pct >= 0 ? '+' : ''}{r.leaf_change_pct.toFixed(1)}%</span>)</>
            : <> · leaf cover: not enough measurements around it</>}
        </div>
      ))}
      {data.waterings && data.waterings.length === 0 && <div className="ctrl-note">No waterings on this shelf in the last 48 hours.</div>}
    </div>
  );
}

// The plants panel under a stored picture: counts, overlay switch, and the
// correction editor for Growers.
function useCapturePlants(store, captureId) {
  const [v, setV] = React.useState(null); // { found, corrected }
  React.useEffect(() => {
    if (!captureId) { setV(null); return undefined; }
    let live = true;
    store.capture(captureId).then((r) => { if (live) setV(r.plants || null); }).catch(() => { if (live) setV(null); });
    return () => { live = false; };
  }, [store, captureId]);
  return [v, setV];
}

// ---- live view ----------------------------------------------------------------

// A camera is live when its last live frame is under a minute old.
const isLive = (cam) => !!cam.live_at && Date.now() - new Date(cam.live_at).getTime() < 60000;

// LiveView polls the newest frame about once a second while the page is
// visible. Each frame is loaded off-screen and swapped in when complete, so
// the picture never flashes blank. Polling is what tells the camera box
// someone is watching (it then sends every couple of seconds).
function LiveView({ cam, store, onBig, showPlants }) {
  const [src, setSrc] = React.useState('');
  const [plants, setPlants] = React.useState([]);
  const [lv, setLv] = React.useState(null); // { names, tally, candidates }
  const [at, setAt] = React.useState(0);
  const [lost, setLost] = React.useState(false);
  React.useEffect(() => {
    let stop = false, timer = 0;
    const next = (wait) => { if (!stop) timer = setTimeout(load, wait); };
    function load() {
      if (document.visibilityState === 'hidden') { next(2000); return; }
      const url = store.liveUrl(cam.camera_key);
      const img = new Image();
      img.onload = () => {
        if (stop) return;
        setSrc(url); setAt(Date.now()); setLost(false);
        if (showPlants && store.livePlants) {
          store.livePlants(cam.camera_key).then((r) => { if (!stop) { setPlants(r.plants || []); setLv(r); } }).catch(() => {});
        }
        next(1000);
      };
      img.onerror = () => { if (stop) return; setLost(true); next(4000); };
      img.src = url;
    }
    load();
    return () => { stop = true; clearTimeout(timer); };
  }, [cam.camera_key, store, showPlants]);
  return (
    <div className="cm-live">
      {src
        ? <div className="cm-frame">
            <img className="cm-img" src={src} alt={'Live view of ' + cam.name} onClick={() => onBig(src)}/>
            {showPlants && <PlantLayer plants={plants} labels={lv ? labelsFor(plants, lv.names, lv.candidates, false) : null} editing={false}/>}
            {showPlants && lv && <PlantLabels plants={plants} labels={labelsFor(plants, lv.names, lv.candidates, false)}/>}
          </div>
        : <div className="cm-noimg">{lost ? 'The camera is not sending a live view right now.' : 'Connecting to the camera…'}</div>}
      <div className="cm-livebar"><span className={'cm-dot' + (src && !lost ? ' on' : '')}></span>
        {src && !lost ? 'Live · ' + new Date(at).toLocaleTimeString() : lost && src ? 'Live view paused · last frame ' + new Date(at).toLocaleTimeString() : 'Live'}
        {showPlants && src ? <span className="cm-count">{plants.length} {plants.length === 1 ? 'plant' : 'plants'} found</span> : null}</div>
      {showPlants && lv && src && <SpeciesKey cands={lv.candidates} tally={lv.tally} total={plants.length}/>}
    </div>
  );
}

// ---- one camera: picture, earlier pictures, per-batch rows --------------------

function CameraPanel({ cam, store, canLog, shelfName, onLogged, insights }) {
  const [showPlants, setShowPlants] = React.useState(true);
  const [edit, setEdit] = React.useState(null);    // working list while correcting
  const [saving, setSaving] = React.useState(false);
  const [list, setList] = React.useState(null);   // earlier captures, newest first
  const [at, setAt] = React.useState(0);          // index into list; 0 = newest
  const [shown, setShown] = React.useState(null); // { capture, batches } for an earlier picture
  const [big, setBig] = React.useState('');      // URL shown full size, '' = none
  const [view, setView] = React.useState(isLive(cam) ? 'live' : 'stills');
  const live = isLive(cam);
  const [busy, setBusy] = React.useState('');
  const [note, setNote] = React.useState('');
  const latestId = cam.latest ? cam.latest.id : 0;

  // A new picture arrived: go back to showing the newest and re-read the list.
  React.useEffect(() => {
    setAt(0); setShown(null);
    if (!latestId) { setList(null); return undefined; }
    let live = true;
    store.captures(cam.camera_key, 200).then((r) => { if (live) setList(r.captures || []); }).catch(() => { if (live) setList([]); });
    return () => { live = false; };
  }, [latestId, cam.camera_key, store]);
  const pick = (i) => {
    setAt(i);
    if (i === 0 || !list || !list[i]) { setShown(null); return; }
    store.capture(list[i].id).then(setShown).catch(() => setShown(null));
  };

  const capture = shown ? shown.capture : cam.latest;
  const [pv, setPv] = useCapturePlants(store, insights && view === 'stills' && capture ? capture.id : 0);
  const [asking, setAsking] = React.useState(false);
  const ask = () => {
    setAsking(true); setNote('');
    store.assess(capture.id).catch((e) => { setNote((e && e.message) || 'Could not ask the vision model.'); setAsking(false); });
  };
  // While the model is reading, re-read the still every few seconds.
  const aiBusy = !!(pv && pv.ai && pv.ai.running) || asking;
  React.useEffect(() => {
    if (!aiBusy || !capture) return undefined;
    const started = Date.now();
    const t = setInterval(() => {
      store.capture(capture.id).then((r) => {
        if (!r.plants) return;
        setPv(r.plants);
        if (!r.plants.ai || !r.plants.ai.running) { if (Date.now() - started > 4000) setAsking(false); }
      }).catch(() => {});
    }, 4000);
    return () => clearInterval(t);
  }, [aiBusy, capture && capture.id]); // eslint-disable-line react-hooks/exhaustive-deps
  React.useEffect(() => { setEdit(null); }, [capture && capture.id, view]);
  const cands = (pv && pv.candidates) || [];
  const current = pv ? (pv.corrected ? pv.corrected.plants : pv.found).map((x, i) => ({
    ...x, state: 'kept', autoName: pv.names && pv.names[i] && pv.names[i].why !== 'named by a person' ? pv.names[i].species : '',
  })) : [];
  const startEdit = () => { setNote(''); setEdit(current); };
  // Tapping a box steps through: the camera's guess → first species →
  // second species → not a plant → back to the guess. A drawn box is removed
  // instead of rejected.
  const toggle = (i) => setEdit((list) => {
    const p = list[i];
    const order = [''].concat(cands.map((c) => c.name));
    if (p.state === 'rejected') return list.map((x, j) => j === i ? { ...x, state: 'kept', species: '' } : x);
    const next = order.indexOf(p.species || '') + 1;
    if (next >= order.length) return p.state === 'added' ? list.filter((_, j) => j !== i) : list.map((x, j) => j === i ? { ...x, state: 'rejected', species: '' } : x);
    return list.map((x, j) => j === i ? { ...x, species: order[next] } : x);
  });
  const draw = (b) => setEdit((list) => list.concat([{ ...b, state: 'added', species: cands.length === 1 ? cands[0].name : '' }]));
  const save = () => {
    setSaving(true);
    const plants = edit.filter((x) => x.state !== 'rejected').map(({ x, y, w, h, kind, elong, fill, species }) => {
      const out = { x, y, w, h };
      if (kind) out.kind = kind;
      if (elong) out.elong = elong;
      if (fill) out.fill = fill;
      if (species) out.species = species;
      return out;
    });
    store.savePlants(capture.id, plants).then((r) => { setPv(r); setEdit(null); setNote('Saved. ' + plants.length + (plants.length === 1 ? ' plant' : ' plants') + ' in this picture.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not save the correction.')).finally(() => setSaving(false));
  };
  // A carried correction (the last one from an earlier still) is not this
  // still's own: going back to the camera's boxes saves those instead.
  const carried = !!(pv && pv.corrected && pv.corrected.carried_from);
  const strip = (list) => list.map(({ x, y, w, h, kind, elong, fill, species }) => {
    const out = { x, y, w, h };
    if (kind) out.kind = kind;
    if (elong) out.elong = elong;
    if (fill) out.fill = fill;
    if (species) out.species = species;
    return out;
  });
  const keepCarried = () => {
    setSaving(true);
    store.savePlants(capture.id, strip(pv.corrected.plants)).then((r) => { setPv(r); setNote('Kept for this picture.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not save the correction.')).finally(() => setSaving(false));
  };
  const reset = () => {
    setSaving(true);
    (carried ? store.savePlants(capture.id, strip(pv.found)) : store.resetPlants(capture.id)).then((r) => { setPv(r); setEdit(null); setNote('Back to what the camera found.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not undo the correction.')).finally(() => setSaving(false));
  };
  const plantCount = (list) => list.length + (list.length === 1 ? ' plant' : ' plants');
  const batches = shown ? (shown.batches || []) : (cam.batches || []);
  const where = shelfName(cam.zone_key);
  const logCount = (b) => {
    setBusy(b.batch_code); setNote('');
    store.logCount(b.batch_code, b.with_plant)
      .then(() => { setNote('Logged ' + b.with_plant + ' as the count for ' + b.batch_code + '.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not log the count.'))
      .finally(() => setBusy(''));
  };

  return (
    <div className="panel cm-cam">
      <div className="ph">
        <div className="pt">{cam.name}{where ? ' · ' + where : ''}</div>
        <div className="pm">{!cam.enabled ? 'Switched off' : capture ? 'Picture ' + dayAndClock(capture.captured_at) + (shown ? '' : ' · ' + ago(capture.captured_at)) : 'No picture yet'}</div>
      </div>
      <div className="pb">
        {(live || view === 'live') && (
          <div className="cm-seg" role="tablist" aria-label={'View of ' + cam.name}>
            <button role="tab" aria-selected={view === 'live'} className={view === 'live' ? 'on' : ''} onClick={() => setView('live')}>Live</button>
            <button role="tab" aria-selected={view === 'stills'} className={view === 'stills' ? 'on' : ''} onClick={() => setView('stills')}>Record</button>
          </div>
        )}
        {view === 'live'
          ? <LiveView cam={cam} store={store} onBig={setBig} showPlants={insights && showPlants}/>
          : capture && capture.has_image
            ? <div className="cm-frame">
                <img className="cm-img" src={store.imageUrl(capture.id)} alt={'Picture of ' + cam.name + ' taken ' + dayAndClock(capture.captured_at)}
                  onClick={edit ? undefined : () => setBig(store.imageUrl(capture.id))}/>
                {insights && (showPlants || edit) && pv && <PlantLayer plants={edit || current}
                  labels={labelsFor(edit || current, pv.names, cands, !!edit)} editing={!!edit} onToggle={toggle} onDraw={draw}/>}
                {insights && (showPlants || edit) && pv && <PlantLabels plants={edit || current} labels={labelsFor(edit || current, pv.names, cands, !!edit)}/>}
              </div>
            : <div className="cm-noimg">{capture ? 'The picture for this time is no longer kept. The numbers are.' : 'Waiting for the first picture from the camera box.'}</div>}
        {insights && (
          <div className="cm-plantbar">
            <label className="cm-check"><input type="checkbox" checked={showPlants} onChange={(e) => setShowPlants(e.target.checked)} disabled={!!edit}/> Show plants</label>
            {view === 'stills' && pv && !edit && (
              <span className="cm-count">{carried
                ? 'Your correction from ' + dayAndClock(pv.corrected.carried_from_at) + ' carried over: ' + plantCount(pv.corrected.plants) + ' · camera found ' + pv.found.length
                : pv.corrected
                ? 'Corrected to ' + plantCount(pv.corrected.plants) + ' by ' + pv.corrected.labeled_by + ' · camera found ' + pv.found.length
                : 'Camera found ' + plantCount(pv.found)}</span>
            )}
            {view === 'stills' && pv && canLog && !edit && capture && capture.has_image && (
              <span className="cm-acts">
                <button className="fx-btn" onClick={startEdit}>Correct</button>
                {carried && <button className="fx-btn" disabled={saving} onClick={keepCarried}>Looks right</button>}
                {pv.corrected && <button className="fx-btn" disabled={saving} onClick={reset}>Use the camera's boxes</button>}
              </span>
            )}
          </div>
        )}
        {insights && view === 'stills' && pv && (showPlants || edit) && <SpeciesKey cands={cands} tally={edit ? null : pv.tally} total={edit ? undefined : (pv.corrected ? pv.corrected.plants.length : pv.found.length)}/>}
        {edit && (
          <div className="cm-editbar">
            <div className="ctrl-note">Tap a box to name it: {cands.length ? cands.map((c) => shortName(c.name) + ' ' + c.name).join(', then ') + ', then' : ''} not a plant, then back to the camera's guess. Drag on the picture to draw a plant the camera missed.
              {' '}{edit.filter((x) => x.state !== 'rejected').length} kept · {edit.filter((x) => x.species).length} named · {edit.filter((x) => x.state === 'rejected').length} rejected · {edit.filter((x) => x.state === 'added').length} drawn</div>
            <div className="cm-acts">
              <button className="fx-btn primary" disabled={saving} onClick={save}>Save</button>
              {/* Austin, 2026-11-28: one button that deletes only the red ✕ boxes. */}
              <button className="fx-btn" disabled={saving || !edit.some((x) => x.state === 'rejected')}
                onClick={() => setEdit((list) => list.filter((x) => x.state !== 'rejected'))}>Delete ✕ boxes</button>
              <button className="fx-btn" disabled={saving} onClick={() => setEdit(null)}>Cancel</button>
            </div>
          </div>
        )}
        {view === 'stills' && latestId > 0 && (
          <div className="cm-scrub">
            <span className="fx-k">Earlier pictures</span>
            <input type="range" min="0" max={Math.max(0, (list ? list.length : 1) - 1)} step="1"
              value={(list ? list.length - 1 : 0) - at} disabled={!list || list.length < 2}
              onChange={(e) => pick((list.length - 1) - parseInt(e.target.value, 10))}
              aria-label={'Earlier pictures from ' + cam.name}/>
            <span className="cm-when">{at === 0 ? 'Newest' : list && list[at] ? dayAndClock(list[at].captured_at) : ''}</span>
          </div>
        )}
        {insights && view === 'stills' && pv && !edit && <AiPanel ai={pv.ai} names={pv.names} canAsk={canLog} onAsk={ask} asking={asking}/>}
        {insights && store.water && <WaterPanel cam={cam} store={store}/>}
        {!shown && (cam.trays_missing || []).length > 0 && capture && (
          <div className="ro-note">The camera could not find {cam.trays_missing.join(', ')} in the newest picture, so {cam.trays_missing.length === 1 ? 'it was' : 'they were'} not counted.</div>
        )}
        {batches.map((b) => {
          const differs = b.count_current != null && b.count_current !== b.with_plant;
          return (
            <div key={b.batch_code} className="ctrl-row">
              <div className="cl"><b>{b.batch_code}</b>{b.species ? <> · <i>{b.species}</i></> : null}
                <small>{['Camera sees a plant in ' + b.with_plant + ' of ' + b.pots + ' pots', 'green cover ' + Number(b.green_pct).toFixed(1) + '%',
                  b.count_current == null ? '' : 'recorded count ' + b.count_current].filter(Boolean).join(' · ')}</small></div>
              {canLog && !shown && differs && <button className="fx-btn" disabled={busy === b.batch_code} onClick={() => logCount(b)}>Log {b.with_plant} as the count</button>}
              <div className="cv">{b.with_plant}<span> / {b.pots}</span></div>
            </div>
          );
        })}
        {insights && capture && batches.length === 0 && <div className="ctrl-note">No tray layout is set for this camera yet, so plants are not matched to batches.</div>}
        {note && <div className="ctrl-note">{note}</div>}
      </div>
      {big && (
        <div className="fx-back" onClick={() => setBig('')}>
          <img className="cm-big" src={big} alt={'Picture of ' + cam.name}/>
        </div>
      )}
    </div>
  );
}

// ---- Steward: one camera's settings and tray layout ---------------------------

const emptyTray = () => ({ name: '', find: 'tags', tags: ['', '', '', ''], quad: ['0.05', '0.05', '0.95', '0.05', '0.95', '0.95', '0.05', '0.95'], rows: 4, cols: 8, blocks: [] });
const CORNERS = ['Top left', 'Top right', 'Bottom right', 'Bottom left'];

function trayToForm(t) {
  const f = emptyTray();
  f.name = t.name || ''; f.rows = t.rows; f.cols = t.cols;
  if (t.quad && t.quad.length === 4) { f.find = 'quad'; f.quad = t.quad.flat().map(String); }
  if (t.tags && t.tags.length === 4) { f.find = 'tags'; f.tags = t.tags.map(String); }
  f.blocks = (t.blocks || []).map((b) => ({ batch_code: b.batch_code, from: String(b.from), to: String(b.to) }));
  return f;
}
function trayFromForm(f) {
  const t = { name: f.name.trim(), rows: intIn(f.rows, 1, 30, 1), cols: intIn(f.cols, 1, 30, 1),
    blocks: f.blocks.filter((b) => b.batch_code).map((b) => ({ batch_code: b.batch_code, from: parseInt(b.from, 10) || 0, to: parseInt(b.to, 10) || 0 })) };
  if (f.find === 'tags') t.tags = f.tags.map((v) => parseInt(v, 10));
  else t.quad = [0, 1, 2, 3].map((i) => [parseFloat(f.quad[i * 2]), parseFloat(f.quad[i * 2 + 1])]);
  return t;
}

function CameraForm({ initial, shelves, batchCodes, onSave, onDelete, onCancel, busy, error }) {
  const isNew = !initial;
  const [key, setKey] = React.useState(initial ? initial.camera_key : '');
  const [name, setName] = React.useState(initial ? initial.name : '');
  const [zone, setZone] = React.useState(initial ? initial.zone_key : '');
  const [enabled, setEnabled] = React.useState(initial ? initial.enabled : true);
  const [trays, setTrays] = React.useState(() => ((initial && initial.layout && initial.layout.trays) || []).map(trayToForm));
  const setTray = (i, patch) => setTrays((ts) => ts.map((t, j) => (j === i ? { ...t, ...patch } : t)));
  const setBlock = (i, bi, patch) => setTray(i, { blocks: trays[i].blocks.map((b, j) => (j === bi ? { ...b, ...patch } : b)) });
  const keyOk = /^[a-z0-9][a-z0-9_-]{0,31}$/.test(key);
  const traysOk = trays.every((t) => (t.find === 'tags' ? t.tags.every((v) => /^\d+$/.test(String(v).trim())) : t.quad.every((v) => !isNaN(parseFloat(v)))));
  const ok = keyOk && name.trim() && traysOk;
  const submit = () => onSave(key, { name: name.trim(), zone_key: zone, enabled, layout: { trays: trays.map(trayFromForm) } });

  return (
    <div className="fx-back" onClick={onCancel}><div className="fx-modal" style={{ maxWidth: '720px' }} onClick={(e) => e.stopPropagation()}>
      <div className="fx-head"><span className="ttl">{isNew ? 'New camera' : 'Edit camera'}</span><span className="x" onClick={onCancel}>&times;</span></div>
      <div className="fx-body">
        <div className="bt-form">
          <Field k="Camera key"><input value={key} disabled={!isNew} onChange={(e) => setKey(e.target.value.toLowerCase())} placeholder="shelf-1" autoFocus={isNew}/></Field>
          <Field k="Name"><input value={name} onChange={(e) => setName(e.target.value)} placeholder="Shelf 1 camera"/></Field>
          <Field k="Looks at"><select value={zone} onChange={(e) => setZone(e.target.value)}><option value="">No shelf chosen</option>{shelves.map((s) => <option key={s.key} value={s.key}>{s.name}</option>)}</select></Field>
          <Field k="Camera"><select value={enabled ? 'on' : 'off'} onChange={(e) => setEnabled(e.target.value === 'on')}><option value="on">On</option><option value="off">Off</option></select></Field>
        </div>
        {isNew && <div className="ctrl-note">The key is the name the camera box uses for this camera. It cannot be changed later.</div>}
        {trays.map((t, i) => (
          <div key={i} className="cm-tray">
            <div className="cm-tray-h"><span className="fx-k">Tray {i + 1}</span><span className="bt-link" onClick={() => setTrays((ts) => ts.filter((_, j) => j !== i))}>Remove tray</span></div>
            <div className="bt-form">
              <Field k="Tray name"><input value={t.name} onChange={(e) => setTray(i, { name: e.target.value })} placeholder="Tray A"/></Field>
              <Field k="The camera finds it by"><select value={t.find} onChange={(e) => setTray(i, { find: e.target.value })}><option value="tags">Four corner tags</option><option value="quad">Four fixed points in the picture</option></select></Field>
              <Field k="Rows of pots"><input type="number" min="1" max="30" value={t.rows} onChange={(e) => setTray(i, { rows: e.target.value })}/></Field>
              <Field k="Pots per row"><input type="number" min="1" max="30" value={t.cols} onChange={(e) => setTray(i, { cols: e.target.value })}/></Field>
            </div>
            <div className="cm-corners">
              {CORNERS.map((c, ci) => (t.find === 'tags'
                ? <Field key={c} k={c + ' tag'}><input type="number" min="0" max="586" value={t.tags[ci]} onChange={(e) => setTray(i, { tags: t.tags.map((v, j) => (j === ci ? e.target.value : v)) })}/></Field>
                : <Field key={c} k={c + ' (across, down)'}><span className="cm-xy">
                    <input type="number" min="0" max="1" step="0.01" value={t.quad[ci * 2]} onChange={(e) => setTray(i, { quad: t.quad.map((v, j) => (j === ci * 2 ? e.target.value : v)) })}/>
                    <input type="number" min="0" max="1" step="0.01" value={t.quad[ci * 2 + 1]} onChange={(e) => setTray(i, { quad: t.quad.map((v, j) => (j === ci * 2 + 1 ? e.target.value : v)) })}/>
                  </span></Field>))}
            </div>
            <div className="ctrl-note">{t.find === 'tags'
              ? 'Tag numbers are the AprilTag numbers printed on the tray’s four corner tags.'
              : 'Points are fractions of the picture: 0 is the left or top edge, 1 is the right or bottom edge.'}
              {' '}Pots are numbered from 1, left to right, then top to bottom: this tray has pots 1 to {intIn(t.rows, 1, 30, 1) * intIn(t.cols, 1, 30, 1)}.</div>
            {t.blocks.map((b, bi) => (
              <div key={bi} className="cm-block">
                <Field k="Batch"><select value={b.batch_code} onChange={(e) => setBlock(i, bi, { batch_code: e.target.value })}><option value="">Choose a batch</option>{batchCodes.map((c) => <option key={c.code} value={c.code}>{c.code} · {c.species}</option>)}</select></Field>
                <Field k="From pot"><input type="number" min="1" value={b.from} onChange={(e) => setBlock(i, bi, { from: e.target.value })}/></Field>
                <Field k="To pot"><input type="number" min="1" value={b.to} onChange={(e) => setBlock(i, bi, { to: e.target.value })}/></Field>
                <span className="bt-link" onClick={() => setTray(i, { blocks: t.blocks.filter((_, j) => j !== bi) })}>Remove</span>
              </div>
            ))}
            <span className="bt-link" onClick={() => setTray(i, { blocks: t.blocks.concat([{ batch_code: '', from: '', to: '' }]) })}>Add a block of pots</span>
          </div>
        ))}
        <span className="bt-link" onClick={() => setTrays((ts) => ts.concat([emptyTray()]))}>Add a tray</span>
      </div>
      <div className="fx-foot"><span className="note">{error || (keyOk || !key ? 'A block of pots that holds one batch is counted as that batch.' : 'The key is lower-case letters, digits, - and _.')}</span>
        {!isNew && <button className="fx-btn danger" disabled={busy} onClick={() => onDelete(key)}>Remove camera</button>}
        <button className="fx-btn" onClick={onCancel}>Cancel</button>
        <button className="fx-btn primary" disabled={!ok || busy} onClick={submit}>{busy ? 'Saving…' : 'Save'}</button></div>
    </div></div>
  );
}

// ---- Steward: settings, cameras, camera boxes ---------------------------------

function SettingsPanel({ settings, onSave }) {
  const [v, setV] = React.useState(settings);
  const [state, setState] = React.useState('');
  React.useEffect(() => { setV(settings); }, [JSON.stringify(settings)]);
  const set = (k) => (e) => setV((p) => ({ ...p, [k]: e.target.value }));
  const dirty = JSON.stringify(v) !== JSON.stringify(settings);
  const save = () => {
    setState('Saving…');
    onSave({ enabled: v.enabled === true || v.enabled === 'on', only_when_lit: v.only_when_lit === true || v.only_when_lit === 'yes',
      interval_minutes: intIn(v.interval_minutes, 5, 240, 15), keep_days: intIn(v.keep_days, 1, 365, 14),
      plants_lost_alert: intIn(v.plants_lost_alert, 0, 500, 2), green_drop_pct: intIn(v.green_drop_pct, 0, 100, 30),
      silent_minutes: intIn(v.silent_minutes, 0, 1440, 90) })
      .then(() => setState('Saved.')).catch((e) => setState((e && e.message) || 'Could not save.'));
  };
  return (
    <div className="panel cm-set">
      <div className="ph"><div className="pt">Camera settings</div><div className="pm">Steward</div></div>
      <div className="pb">
        <div className="bt-form">
          <Field k="Cameras"><select value={v.enabled === true || v.enabled === 'on' ? 'on' : 'off'} onChange={set('enabled')}><option value="on">On</option><option value="off">Off</option></select></Field>
          <Field k="A picture every (minutes)"><input type="number" min="5" max="240" value={v.interval_minutes} onChange={set('interval_minutes')}/></Field>
          <Field k="Take pictures"><select value={v.only_when_lit === true || v.only_when_lit === 'yes' ? 'yes' : 'no'} onChange={set('only_when_lit')}><option value="yes">Only while the lights are on</option><option value="no">Day and night</option></select></Field>
          <Field k="Keep every picture for (days)"><input type="number" min="1" max="365" value={v.keep_days} onChange={set('keep_days')}/></Field>
          <Field k="Alert when a batch loses this many plants"><input type="number" min="0" max="500" value={v.plants_lost_alert} onChange={set('plants_lost_alert')}/></Field>
          <Field k="Alert when green cover falls by (% in a day)"><input type="number" min="0" max="100" value={v.green_drop_pct} onChange={set('green_drop_pct')}/></Field>
          <Field k="Alert when a camera is silent for (minutes)"><input type="number" min="0" max="1440" value={v.silent_minutes} onChange={set('silent_minutes')}/></Field>
        </div>
        <div className="ctrl-note">An alert set to 0 is switched off. After the keep period, one picture a day is kept for each camera. The counts are kept for good.</div>
        <div className="bt-bar"><button className="fx-btn primary" disabled={!dirty} onClick={save}>Save settings</button><span className="cm-state">{state}</span></div>
      </div>
    </div>
  );
}

function BoxesPanel({ store }) {
  const [list, setList] = React.useState(null);
  const [name, setName] = React.useState('');
  const [made, setMade] = React.useState(null);
  const [err, setErr] = React.useState('');
  const reload = React.useCallback(() => store.devices().then((r) => setList(r.devices || [])).catch((e) => setErr(e.message)), [store]);
  React.useEffect(() => { reload(); }, [reload]);
  const add = () => { setErr(''); store.createDevice(name.trim()).then((d) => { setMade(d); setName(''); reload(); }).catch((e) => setErr((e && e.message) || 'Could not add it.')); };
  const remove = (d) => { setErr(''); store.deleteDevice(d.id).then(reload).catch((e) => setErr(e.message)); };
  return (
    <div className="panel cm-set">
      <div className="ph"><div className="pt">Camera boxes</div><div className="pm">Steward</div></div>
      <div className="pb">
        {list && list.length === 0 && <div className="ctrl-note">No camera box has been added. A box needs a token before it can send pictures.</div>}
        {(list || []).map((d) => (
          <div key={d.id} className="ctrl-row">
            <div className="cl"><b>{d.name}</b><small>{d.last_seen_at ? 'Last heard from ' + dayAndClock(d.last_seen_at) + ' · ' + ago(d.last_seen_at) : 'Has not sent anything yet'}</small></div>
            <button className="fx-btn" onClick={() => remove(d)}>Remove</button>
          </div>
        ))}
        {made && <div className="ro-note cm-token"><span>Token for {made.name}. Copy it into the camera box now. It is not shown again.</span><code>{made.token}</code></div>}
        <div className="cm-add">
          <Field k="New camera box"><input value={name} onChange={(e) => setName(e.target.value)} placeholder="Jetson on the rack"/></Field>
          <button className="fx-btn" disabled={!name.trim()} onClick={add}>Make a token</button>
        </div>
        {err && <div className="bt-err">{err}</div>}
      </div>
    </div>
  );
}

// ---- the tab -------------------------------------------------------------------

function CamerasTab({ store, role }) {
  const [st, setSt] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [form, setForm] = React.useState(null);  // null | 'new' | camera
  const [busy, setBusy] = React.useState(false);
  const [formErr, setFormErr] = React.useState('');
  const [batchCodes, setBatchCodes] = React.useState([]);
  const [asked, setAsked] = React.useState('');
  const canWork = role === 'Grower' || role === 'Steward';
  const canManage = role === 'Steward';
  const shelves = (store && store.shelves) || [];
  const shelfName = (key) => (shelves.find((s) => s.key === key) || {}).name || '';

  const reload = React.useCallback(() => {
    if (!store) return Promise.resolve();
    return store.status().then((r) => { setSt(r); setErr(''); })
      .catch((e) => setErr((e && e.message) || 'Could not read the cameras.'));
  }, [store]);
  React.useEffect(() => {
    reload();
    const t = setInterval(reload, 60000);
    return () => clearInterval(t);
  }, [reload]);
  React.useEffect(() => {
    if (!store || !canManage) return;
    store.batches().then((r) => setBatchCodes((r.batches || []).map((b) => ({ code: b.batch_code, species: b.species })))).catch(() => {});
  }, [store, canManage]);

  if (!store) return <div className="db-h"><div className="ttl">Cameras</div><div className="sub">Available on a running unit</div></div>;

  // Cameras in shelf order (Shelf 2 above Shelf 3), then by key.
  const cams = ((st && st.cameras) || []).slice().sort((a, b) =>
    (a.zone_key || '~').localeCompare(b.zone_key || '~') || a.camera_key.localeCompare(b.camera_key));
  const alerts = (st && st.alerts) || [];
  const saveCamera = (key, body) => {
    setBusy(true); setFormErr('');
    store.saveCamera(key, body).then(() => { setForm(null); return reload(); })
      .catch((e) => setFormErr((e && e.message) || 'Could not save.')).finally(() => setBusy(false));
  };
  const deleteCamera = (key) => {
    setBusy(true); setFormErr('');
    store.deleteCamera(key).then(() => { setForm(null); return reload(); })
      .catch((e) => setFormErr((e && e.message) || 'Could not remove it.')).finally(() => setBusy(false));
  };
  const ask = () => { setAsked('Asking…'); store.captureNow().then(() => { setAsked('Asked. The camera box takes it within a minute.'); reload(); }).catch((e) => setAsked((e && e.message) || 'Could not ask.')); };
  const ack = (a) => store.ackAlert(a.id).then(reload).catch((e) => setErr(e.message));
  const off = st && st.settings && !st.settings.enabled;

  return (
    <div className="cm">
      <div className="db-h">
        <div className="ttl">Cameras</div>
        <div className="sub">A picture of each shelf · what the camera counts · what it flags</div>
      </div>
      {!role && <div className="ro-note">Pictures and live views only. Sign in to see what the cameras count and flag.</div>}
      {err && <div className="ro-note">{err}</div>}
      {off && <div className="ro-note">The cameras are switched off in the camera settings. No pictures are being taken.</div>}
      {canWork && cams.length > 0 && (
        <div className="bt-bar">
          <button className="fx-btn primary" disabled={off || (st && st.capture_requested)} onClick={ask}>Take a picture now</button>
          <span className="cm-state">{st && st.capture_requested && !asked ? 'A picture has been asked for.' : asked}</span>
        </div>
      )}

      {alerts.length > 0 && (
        <div className="panel cm-alerts">
          <div className="ph"><div className="pt">Camera alerts</div><div className="pm">{alerts.length} open</div></div>
          <div className="pb">
            {alerts.map((a) => (
              <div key={a.id} className="ctrl-row">
                <div className="cl">{a.message}<small>{[ALERT_WORDS[a.kind] || a.kind, 'since ' + dayAndClock(a.opened_at),
                  a.acked_at ? 'acknowledged' + (a.acked_by ? ' by ' + a.acked_by : '') : ''].filter(Boolean).join(' · ')}</small></div>
                {canWork && !a.acked_at && <button className="fx-btn" onClick={() => ack(a)}>Acknowledge</button>}
              </div>
            ))}
            <div className="ctrl-note">An alert closes by itself when the camera sees the problem is gone.</div>
          </div>
        </div>
      )}

      {st && cams.length === 0 && <div className="panel"><div className="pb"><div className="ctrl-note">{canManage ? 'No cameras yet. Add one below, then add the camera box.' : 'No cameras are set up yet.'}</div></div></div>}
      {cams.map((c) => <CameraPanel key={c.camera_key} cam={c} store={store} canLog={canWork} shelfName={shelfName} onLogged={reload} insights={!!(st && st.insights)}/>)}

      {canManage && st && (
        <>
          <div className="panel cm-set">
            <div className="ph"><div className="pt">Cameras and tray layouts</div><div className="pm">Steward</div></div>
            <div className="pb">
              {cams.map((c) => (
                <div key={c.camera_key} className="ctrl-row">
                  <div className="cl"><b>{c.name}</b><small>{[c.camera_key, shelfName(c.zone_key) || 'no shelf chosen', c.enabled ? 'on' : 'off',
                    (c.layout.trays || []).length + ((c.layout.trays || []).length === 1 ? ' tray' : ' trays')].join(' · ')}</small></div>
                  <button className="fx-btn" onClick={() => { setFormErr(''); setForm(c); }}>Edit</button>
                </div>
              ))}
              <div className="bt-bar cm-addbar"><button className="fx-btn" onClick={() => { setFormErr(''); setForm('new'); }}>Add a camera</button></div>
            </div>
          </div>
          <SettingsPanel settings={st.settings} onSave={(v) => store.saveSettings(v).then(reload)}/>
          <BoxesPanel store={store}/>
        </>
      )}

      {form && <CameraForm initial={form === 'new' ? null : form} shelves={shelves} batchCodes={batchCodes}
        onSave={saveCamera} onDelete={deleteCamera} onCancel={() => setForm(null)} busy={busy} error={formErr}/>}
    </div>
  );
}

export { CamerasTab };
