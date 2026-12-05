// Cameras (ported from design/cameras.jsx, 2026-12-04): a live view and a
// record of pictures of each shelf, what the camera counts, its alerts, the
// plant boxes a Grower can correct, the vision model's read, and the water
// response. Anyone can look; a Grower asks for a picture, acknowledges an
// alert, corrects boxes and logs a count to a batch. The Steward's camera
// settings, cameras, tray layouts and camera boxes now live in Rack
// settings · Cameras (exported from here as CameraSettingsSection).
//
// The cameras are an optional add-on with its own service (docs/ADDONS.md):
// every call goes through the controller's proxy to the add-on's prefix
// (live/vision.js). Nothing calls it until GET /addons says it is installed
// and answering; otherwise the page says so plainly.
import React from 'react';
import { useUnit, gate, Modal, Seg, Num, F, Lock, useConfirm, dayClock, ago, Switch } from './ui.jsx';

const pad = (n) => String(n).padStart(2, '0');
const intIn = (v, lo, hi, dflt) => { const n = parseInt(v, 10); return isNaN(n) ? dflt : Math.min(hi, Math.max(lo, n)); };
export const ALERT_WORDS = { plants_lost: 'Fewer plants', green_drop: 'Less green', camera_silent: 'Camera quiet' };
const hm = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ' ' + d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }); };

// ---- plant boxes ----------------------------------------------------------------
const MIN_BOX = 0.015; // a drawn box smaller than this share of the picture is a stray tap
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
  const [drag, setDrag] = React.useState(null);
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
    <svg ref={svg} className={'cm-plants' + (editing ? ' editing' : '')} viewBox="0 0 1 1" preserveAspectRatio="none" aria-hidden={!editing}
      onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={() => setDrag(null)}>
      {plants.map((p, i) => (
        <rect key={i} x={p.x} y={p.y} width={p.w} height={p.h} vectorEffect="non-scaling-stroke"
          className={'cm-box ' + ((labels && labels[i] && labels[i].cls) || (p.kind === 'pink' ? 'pink' : 'green'))}
          onPointerDown={editing ? (e) => { e.stopPropagation(); onToggle(i); } : undefined} />
      ))}
      {drag && <rect x={Math.min(drag.x0, drag.x1)} y={Math.min(drag.y0, drag.y1)} width={Math.abs(drag.x1 - drag.x0)}
        height={Math.abs(drag.y1 - drag.y0)} className="cm-box added" vectorEffect="non-scaling-stroke" />}
    </svg>
  );
}
function PlantLabels({ plants, labels }) {
  return (
    <div className="cm-labels" aria-hidden="true">
      {plants.map((p, i) => labels && labels[i] ? (
        <span key={i} className={'cm-tag ' + labels[i].cls} style={{ left: (p.x * 100) + '%', top: (p.y * 100) + '%' }} title={labels[i].title}>{labels[i].text}</span>
      ) : null)}
    </div>
  );
}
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
function SpeciesKey({ cands, tally, total }) {
  if (!cands || !cands.length) return <p className="note">No plants are recorded for this shelf, so the camera cannot name them. Add them in the shelf's settings.</p>;
  return (
    <div className="cm-key">
      {cands.map((c, i) => <span key={c.name} className={'cm-keyitem sp' + i}><i></i>{shortName(c.name)} · {c.name}{tally ? ' · ' + (tally[c.name] || 0) : ''}</span>)}
      <span className="cm-keyitem unsure"><i></i>? · unsure{tally ? ' · ' + (tally[''] || 0) : ''}</span>
      {typeof total === 'number' ? <span className="cm-keyitem total">{total} {total === 1 ? 'plant' : 'plants'}</span> : null}
    </div>
  );
}

// ---- water response ----------------------------------------------------------------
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
    <svg className="cm-water" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Leaf cover and soil moisture over the last two days, with waterings">
      {(data.waterings || []).map((w, i) => {
        const x0 = Math.max(L, x(w.started_at)), x1 = Math.min(W - R, x(w.ended_at || new Date().toISOString()));
        return <rect key={i} className="wband" x={x0} y={T} width={Math.max(2, x1 - x0)} height={H - T - B} />;
      })}
      <line className="axis" x1={L} y1={H - B} x2={W - R} y2={H - B} />
      {ticks.map((t) => <text key={t} className="tick" x={x(t)} y={H - 6} textAnchor="middle">{pad(new Date(t).getHours())}:00</text>)}
      <text className="tick leaf" x={4} y={T + 8}>{leafMax.toFixed(0)}%</text>
      <text className="tick moist" x={W - 4} y={T + 8} textAnchor="end">100%</text>
      {mo.length > 1 && <path className="moist" d={path(mo.map((p) => [x(p.at), ym(p.avg)]))} />}
      {ms.length > 1 && <path className="leaf" d={path(ms.map((m) => [x(m.at), yl(m.leaf_pct)]))} />}
      {ms.length === 1 && <circle className="leafdot" cx={x(ms[0].at)} cy={yl(ms[0].leaf_pct)} r="3" />}
    </svg>
  );
}

const HEALTH_WORDS = { wilting: 'wilting', yellowing: 'yellowing', browning: 'browning', damaged: 'damaged', dead: 'dead' };
function AiPanel({ ai, names, canAsk, onAsk, asking }) {
  if (!ai) return null;
  if (!ai.available && !ai.result) {
    return <div className="cm-sub"><span className="mono">Vision model</span><p className="note">No vision model key is installed on the controller, so pictures are read by the colour finder only.</p></div>;
  }
  const r = ai.result;
  const flagged = (names || []).map((n, i) => ({ n, i })).filter(({ n }) => HEALTH_WORDS[n.health]);
  return (
    <div className="cm-sub">
      <div className="cm-subhd"><span className="mono">Vision model{ai.model ? ' · ' + ai.model : ''}</span>
        <span className="cm-count">{ai.running || asking ? 'Reading the picture…' : ai.at ? 'read ' + hm(ai.at) + (ai.cost_usd ? ' · $' + ai.cost_usd.toFixed(3) : '') : 'not read yet'}</span></div>
      {ai.error && <div className="notice bad">The vision model could not read this picture: {ai.error}</div>}
      {r && <p className="cm-aisum">{r.summary}</p>}
      {r && r.concerns && r.concerns.length > 0 && <ul className="cm-aiconcerns">{r.concerns.map((c, i) => <li key={i}>{c}</li>)}</ul>}
      {flagged.length > 0 && <div className="cm-aiflags">{flagged.map(({ n, i }) => <span key={i} className="cm-aiflag">#{i + 1} {n.species || 'unsure'} · {n.health}{n.note ? ' · ' + n.note : ''}</span>)}</div>}
      {r && (r.missed_plants > 0 || (r.not_plant_boxes || []).length > 0) && (
        <p className="note">{r.missed_plants > 0 ? 'It sees ' + r.missed_plants + ' plant' + (r.missed_plants === 1 ? '' : 's') + ' with no box. ' : ''}
          {(r.not_plant_boxes || []).length > 0 ? 'Boxes it says are not plants: ' + r.not_plant_boxes.map((n) => '#' + n).join(', ') + '.' : ''}</p>
      )}
      {canAsk && ai.available && <div className="btn-row"><button type="button" className="btn" disabled={ai.running || asking} onClick={onAsk}>{ai.at ? 'Ask the vision model again' : 'Ask the vision model'}</button></div>}
    </div>
  );
}

function WaterPanel({ cam, svc }) {
  const [data, setData] = React.useState(null);
  const [err, setErr] = React.useState('');
  React.useEffect(() => {
    let live = true;
    const load = () => svc.vision.water(cam.camera_key, 48).then((r) => { if (live) { setData(r); setErr(''); } })
      .catch((e) => { if (live) setErr((e && e.message) || 'Could not read the water record.'); });
    load();
    const t = setInterval(load, 120000);
    return () => { live = false; clearInterval(t); };
  }, [cam.camera_key, svc]);
  if (err) return <p className="note">{err}</p>;
  if (!data) return null;
  const resps = (data.responses || []).slice(-3).reverse();
  const last = (data.measures || [])[(data.measures || []).length - 1];
  const moist = (data.moisture || [])[(data.moisture || []).length - 1];
  return (
    <div className="cm-sub">
      <div className="cm-subhd"><span className="mono">Water response · last 48 h</span>
        <span className="cm-legend"><i className="leaf"></i>leaf cover{last ? ' ' + last.leaf_pct.toFixed(1) + '%' : ''} <i className="moist"></i>soil moisture{moist ? ' ' + moist.avg.toFixed(0) + '%' : ''} <i className="wband"></i>watering</span></div>
      <WaterChart data={data} />
      {(data.measures || []).length === 0 && <p className="note">No leaf measurements yet. The camera measures every 10 minutes while the lights are on.</p>}
      {resps.map((r) => (
        <div key={r.started_at} className="cm-resp">
          <b>{hm(r.started_at)}</b> · {r.minutes} min soak
          {r.moisture_before != null && r.moisture_after != null ? <> · moisture {r.moisture_before.toFixed(0)}→{r.moisture_after.toFixed(0)}%</> : null}
          {r.leaf_change_pct != null
            ? <> · leaf cover {r.leaf_before.toFixed(1)}→{r.leaf_after.toFixed(1)}% (<span className={r.leaf_change_pct >= 0 ? 'up' : 'down'}>{r.leaf_change_pct >= 0 ? '+' : ''}{r.leaf_change_pct.toFixed(1)}%</span>)</>
            : <> · leaf cover: not enough measurements around it</>}
        </div>
      ))}
      {data.waterings && data.waterings.length === 0 && <p className="note">No waterings on this shelf in the last 48 hours.</p>}
    </div>
  );
}

function useCapturePlants(svc, captureId) {
  const [v, setV] = React.useState(null);
  React.useEffect(() => {
    if (!captureId) { setV(null); return undefined; }
    let live = true;
    svc.vision.capture(captureId).then((r) => { if (live) setV(r.plants || null); }).catch(() => { if (live) setV(null); });
    return () => { live = false; };
  }, [svc, captureId]);
  return [v, setV];
}

// ---- live view --------------------------------------------------------------------
const isLive = (cam) => !!cam.live_at && Date.now() - new Date(cam.live_at).getTime() < 60000;
function LiveView({ cam, svc, onBig, showPlants }) {
  const [src, setSrc] = React.useState('');
  const [plants, setPlants] = React.useState([]);
  const [lv, setLv] = React.useState(null);
  const [at, setAt] = React.useState(0);
  const [lost, setLost] = React.useState(false);
  React.useEffect(() => {
    let stop = false, timer = 0;
    const next = (wait) => { if (!stop) timer = setTimeout(load, wait); };
    function load() {
      if (document.visibilityState === 'hidden') { next(2000); return; }
      const url = svc.liveUrl(cam.camera_key);
      const img = new Image();
      img.onload = () => {
        if (stop) return;
        setSrc(url); setAt(Date.now()); setLost(false);
        if (showPlants && svc.vision.livePlants) {
          svc.vision.livePlants(cam.camera_key).then((r) => { if (!stop) { setPlants(r.plants || []); setLv(r); } }).catch(() => {});
        }
        next(1000);
      };
      img.onerror = () => { if (stop) return; setLost(true); next(4000); };
      img.src = url;
    }
    load();
    return () => { stop = true; clearTimeout(timer); };
  }, [cam.camera_key, svc, showPlants]);
  return (
    <div>
      {src
        ? <div className="cm-frame">
            <img className="cm-img" src={src} alt={'Live view of ' + cam.name} onClick={() => onBig(src)} />
            {showPlants && <PlantLayer plants={plants} labels={lv ? labelsFor(plants, lv.names, lv.candidates, false) : null} editing={false} />}
            {showPlants && lv && <PlantLabels plants={plants} labels={labelsFor(plants, lv.names, lv.candidates, false)} />}
          </div>
        : <div className="cm-noimg">{lost ? 'The camera is not sending a live view right now.' : 'Connecting to the camera…'}</div>}
      <div className="cm-plantbar"><span className="cm-count">{src && !lost ? 'Live · ' + new Date(at).toLocaleTimeString() : lost && src ? 'Live view paused · last frame ' + new Date(at).toLocaleTimeString() : 'Live'}</span>
        {showPlants && src ? <span className="cm-count">{plants.length} {plants.length === 1 ? 'plant' : 'plants'} found</span> : null}</div>
      {showPlants && lv && src && <SpeciesKey cands={lv.candidates} tally={lv.tally} total={plants.length} />}
    </div>
  );
}

const strip = (list) => list.map(({ x, y, w, h, kind, elong, fill, species }) => {
  const out = { x, y, w, h };
  if (kind) out.kind = kind;
  if (elong) out.elong = elong;
  if (fill) out.fill = fill;
  if (species) out.species = species;
  return out;
});

// ---- one camera -------------------------------------------------------------------
function CameraPanel({ cam, canLog, shelfName, onLogged, insights }) {
  const { svc } = useUnit();
  const [showPlants, setShowPlants] = React.useState(true);
  const [edit, setEdit] = React.useState(null);
  const [saving, setSaving] = React.useState(false);
  const [list, setList] = React.useState(null);
  const [at, setAt] = React.useState(0);
  const [shown, setShown] = React.useState(null);
  const [big, setBig] = React.useState('');
  const [view, setView] = React.useState(isLive(cam) ? 'live' : 'stills');
  const live = isLive(cam);
  const [busy, setBusy] = React.useState('');
  const [note, setNote] = React.useState('');
  const latestId = cam.latest ? cam.latest.id : 0;

  React.useEffect(() => {
    setAt(0); setShown(null);
    if (!latestId) { setList(null); return undefined; }
    let alive = true;
    svc.vision.captures(cam.camera_key, 200).then((r) => { if (alive) setList(r.captures || []); }).catch(() => { if (alive) setList([]); });
    return () => { alive = false; };
  }, [latestId, cam.camera_key, svc]);
  const pick = (i) => {
    setAt(i);
    if (i === 0 || !list || !list[i]) { setShown(null); return; }
    svc.vision.capture(list[i].id).then(setShown).catch(() => setShown(null));
  };

  const capture = shown ? shown.capture : cam.latest;
  const [pv, setPv] = useCapturePlants(svc, insights && view === 'stills' && capture ? capture.id : 0);
  const [asking, setAsking] = React.useState(false);
  const ask = () => {
    setAsking(true); setNote('');
    svc.vision.assess(capture.id).catch((e) => { setNote((e && e.message) || 'Could not ask the vision model.'); setAsking(false); });
  };
  const aiBusy = !!(pv && pv.ai && pv.ai.running) || asking;
  React.useEffect(() => {
    if (!aiBusy || !capture) return undefined;
    const started = Date.now();
    const t = setInterval(() => {
      svc.vision.capture(capture.id).then((r) => {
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
  // Tapping a box steps through: the camera's guess, each plant on the shelf,
  // not a plant, then back to the guess. A drawn box is removed instead.
  const toggle = (i) => setEdit((l) => {
    const p = l[i];
    const order = [''].concat(cands.map((c) => c.name));
    if (p.state === 'rejected') return l.map((x, j) => j === i ? { ...x, state: 'kept', species: '' } : x);
    const next = order.indexOf(p.species || '') + 1;
    if (next >= order.length) return p.state === 'added' ? l.filter((_, j) => j !== i) : l.map((x, j) => j === i ? { ...x, state: 'rejected', species: '' } : x);
    return l.map((x, j) => j === i ? { ...x, species: order[next] } : x);
  });
  const draw = (b) => setEdit((l) => l.concat([{ ...b, state: 'added', species: cands.length === 1 ? cands[0].name : '' }]));
  const save = () => {
    setSaving(true);
    const plants = strip(edit.filter((x) => x.state !== 'rejected'));
    svc.vision.putPlants(capture.id, plants).then((r) => { setPv(r); setEdit(null); setNote('Saved. ' + plants.length + (plants.length === 1 ? ' plant' : ' plants') + ' in this picture.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not save the correction.')).finally(() => setSaving(false));
  };
  const carried = !!(pv && pv.corrected && pv.corrected.carried_from);
  const keepCarried = () => {
    setSaving(true);
    svc.vision.putPlants(capture.id, strip(pv.corrected.plants)).then((r) => { setPv(r); setNote('Kept for this picture.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not save the correction.')).finally(() => setSaving(false));
  };
  const reset = () => {
    setSaving(true);
    (carried ? svc.vision.putPlants(capture.id, strip(pv.found)) : svc.vision.removePlants(capture.id)).then((r) => { setPv(r); setEdit(null); setNote('Back to what the camera found.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not undo the correction.')).finally(() => setSaving(false));
  };
  const plantCount = (l) => l.length + (l.length === 1 ? ' plant' : ' plants');
  const batches = shown ? (shown.batches || []) : (cam.batches || []);
  const where = shelfName(cam.zone_key);
  const logCount = (b) => {
    setBusy(b.batch_code); setNote('');
    svc.logCount(b.batch_code, b.with_plant)
      .then(() => { setNote('Logged ' + b.with_plant + ' as the count for ' + b.batch_code + '.'); onLogged(); })
      .catch((e) => setNote((e && e.message) || 'Could not log the count.'))
      .finally(() => setBusy(''));
  };

  return (
    <section className="panel" aria-label={cam.name}>
      <header>
        <h3>{cam.name}{where ? ' · ' + where : ''}</h3>
        <span className="m">{!cam.enabled ? 'Switched off' : capture ? 'Picture ' + dayClock(capture.captured_at) + (shown ? '' : ' · ' + ago(capture.captured_at)) : 'No picture yet'}</span>
      </header>
      {(live || view === 'live') && (
        <div style={{ marginBottom: 10 }}><Seg label={'View of ' + cam.name} value={view} onChange={setView} options={[['live', 'Live'], ['stills', 'Pictures']]} /></div>
      )}
      {view === 'live'
        ? <LiveView cam={cam} svc={svc} onBig={setBig} showPlants={insights && showPlants} />
        : capture && capture.has_image
          ? <div className="cm-frame">
              <img className="cm-img" src={svc.imageUrl(capture.id)} alt={'Picture of ' + cam.name + ' taken ' + dayClock(capture.captured_at)}
                onClick={edit ? undefined : () => setBig(svc.imageUrl(capture.id))} />
              {insights && (showPlants || edit) && pv && <PlantLayer plants={edit || current}
                labels={labelsFor(edit || current, pv.names, cands, !!edit)} editing={!!edit} onToggle={toggle} onDraw={draw} />}
              {insights && (showPlants || edit) && pv && <PlantLabels plants={edit || current} labels={labelsFor(edit || current, pv.names, cands, !!edit)} />}
            </div>
          : <div className="cm-noimg">{capture ? 'The picture for this time is no longer kept. The numbers are.' : 'Waiting for the first picture from the camera box.'}</div>}
      {insights && (
        <div className="cm-plantbar">
          <label className="cm-check"><input type="checkbox" checked={showPlants} onChange={(e) => setShowPlants(e.target.checked)} disabled={!!edit} /> Show plants</label>
          {view === 'stills' && pv && !edit && (
            <span className="cm-count">{carried
              ? 'Your correction from ' + dayClock(pv.corrected.carried_from_at) + ' carried over: ' + plantCount(pv.corrected.plants) + ' · camera found ' + pv.found.length
              : pv.corrected
                ? 'Corrected to ' + plantCount(pv.corrected.plants) + ' by ' + pv.corrected.labeled_by + ' · camera found ' + pv.found.length
                : 'Camera found ' + plantCount(pv.found)}</span>
          )}
          {view === 'stills' && pv && canLog && !edit && capture && capture.has_image && (
            <span className="cm-acts">
              <button type="button" className="btn" onClick={startEdit}>Correct</button>
              {carried && <button type="button" className="btn" disabled={saving} onClick={keepCarried}>Looks right</button>}
              {pv.corrected && <button type="button" className="btn" disabled={saving} onClick={reset}>Use the camera's boxes</button>}
            </span>
          )}
        </div>
      )}
      {insights && view === 'stills' && pv && (showPlants || edit) && <SpeciesKey cands={cands} tally={edit ? null : pv.tally} total={edit ? undefined : (pv.corrected ? pv.corrected.plants.length : pv.found.length)} />}
      {edit && (
        <div className="cm-editbar">
          <p className="note">Tap a box to name it: {cands.length ? cands.map((c) => shortName(c.name) + ' ' + c.name).join(', then ') + ', then' : ''} not a plant, then back to the camera's guess. Drag on the picture to draw a plant the camera missed.
            {' '}{edit.filter((x) => x.state !== 'rejected').length} kept · {edit.filter((x) => x.species).length} named · {edit.filter((x) => x.state === 'rejected').length} rejected · {edit.filter((x) => x.state === 'added').length} drawn</p>
          <div className="cm-acts">
            <button type="button" className="btn primary" disabled={saving} onClick={save}>Save</button>
            <button type="button" className="btn" disabled={saving || !edit.some((x) => x.state === 'rejected')} onClick={() => setEdit((l) => l.filter((x) => x.state !== 'rejected'))}>Delete ✕ boxes</button>
            <button type="button" className="btn" disabled={saving} onClick={() => setEdit(null)}>Cancel</button>
          </div>
        </div>
      )}
      {view === 'stills' && latestId > 0 && (
        <div className="cm-scrub">
          <span className="mono">Earlier pictures</span>
          <input type="range" min="0" max={Math.max(0, (list ? list.length : 1) - 1)} step="1"
            value={(list ? list.length - 1 : 0) - at} disabled={!list || list.length < 2}
            onChange={(e) => pick((list.length - 1) - parseInt(e.target.value, 10))}
            aria-label={'Earlier pictures from ' + cam.name} />
          <span className="cm-when">{at === 0 ? 'Newest' : list && list[at] ? dayClock(list[at].captured_at) : ''}</span>
        </div>
      )}
      {insights && view === 'stills' && pv && !edit && <AiPanel ai={pv.ai} names={pv.names} canAsk={canLog} onAsk={ask} asking={asking} />}
      {insights && svc.vision.water && <WaterPanel cam={cam} svc={svc} />}
      {!shown && (cam.trays_missing || []).length > 0 && capture && (
        <div className="notice">The camera could not find {cam.trays_missing.join(', ')} in the newest picture, so {cam.trays_missing.length === 1 ? 'it was' : 'they were'} not counted.</div>
      )}
      {batches.length > 0 && (
        <div className="list cm-sub">
          {batches.map((b) => {
            const differs = b.count_current != null && b.count_current !== b.with_plant;
            return (
              <div key={b.batch_code} className="row">
                <div><b>{b.batch_code}</b>{b.species ? <> · <i>{b.species}</i></> : null}
                  <small>{['Camera sees a plant in ' + b.with_plant + ' of ' + b.pots + ' pots', 'green cover ' + Number(b.green_pct).toFixed(1) + '%',
                    b.count_current == null ? '' : 'recorded count ' + b.count_current].filter(Boolean).join(' · ')}</small></div>
                <div className="acts">
                  {canLog && !shown && differs && <button type="button" className="btn" disabled={busy === b.batch_code} onClick={() => logCount(b)}>Log {b.with_plant} as the count</button>}
                  <span className="count">{b.with_plant}<span> / {b.pots}</span></span>
                </div>
              </div>
            );
          })}
        </div>
      )}
      {insights && capture && batches.length === 0 && <p className="note">No tray layout is set for this camera yet, so plants are not matched to batches.</p>}
      {note && <p className="note" role="status">{note}</p>}
      {big && (
        <div className="scrim" onClick={() => setBig('')} onKeyDown={(e) => { if (e.key === 'Escape') setBig(''); }} role="dialog" aria-label="Picture, full size">
          <button type="button" className="btn" style={{ position: 'fixed', top: 16, right: 16 }} onClick={() => setBig('')} autoFocus>Close</button>
          <img className="bigpic" src={big} alt={'Picture of ' + cam.name} />
        </div>
      )}
    </section>
  );
}

// ---- is the add-on there? ---------------------------------------------------------------
// u.cameras is { checked, installed, up, title } from GET /addons (v2/live.js).
// Returns null when the add-on can be called, or what to say instead.
export function cameraAddonNotice(cameras) {
  const c = cameras || { checked: false };
  if (!c.checked) return { kind: 'wait', text: 'Looking for the shelf cameras…' };
  if (!c.installed) {
    return { kind: 'none', title: 'Shelf cameras add-on isn’t installed',
      text: 'The shelf cameras are an optional add-on with their own program on the control box. This unit does not have it, so there are no pictures or camera alerts here. Watering, lights and everything else work without it.' };
  }
  if (!c.up) {
    return { kind: 'down', title: 'The shelf cameras aren’t answering',
      text: 'The camera add-on is installed but is not running right now. The controller checks it every few seconds; this page picks it up again by itself. Watering, lights and everything else carry on.' };
  }
  return null;
}
export function CameraAddonNotice({ notice }) {
  if (notice.kind === 'wait') return <p className="note">{notice.text}</p>;
  return (
    <section className="panel" role="status" aria-label={notice.title}>
      <header><h3>{notice.title}</h3></header>
      <p className="note">{notice.text}</p>
    </section>
  );
}

// ---- the page -----------------------------------------------------------------------
export function useShelfNames() {
  const { state } = useUnit();
  const shelves = state.shelves.map((s) => ({ key: s.zoneKey, name: 'Shelf ' + s.n }));
  return [shelves, (key) => (shelves.find((s) => s.key === key) || {}).name || ''];
}

export function CamerasPage() {
  const u = useUnit();
  const notice = cameraAddonNotice(u.cameras);
  if (notice) {
    return (
      <>
        <h2 className="page">Cameras</h2>
        <p className="sub">A picture of each shelf, what the camera counts, and what it flags.</p>
        <CameraAddonNotice notice={notice} />
      </>
    );
  }
  return <CamerasLive />;
}

function CamerasLive() {
  const u = useUnit();
  const { svc } = u;
  const [st, setSt] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [asked, setAsked] = React.useState('');
  const grow = gate(u.role, u.online, 'Grower');
  const [, shelfName] = useShelfNames();
  const reload = React.useCallback(() => svc.vision.status().then((r) => { setSt(r); setErr(''); }).catch((e) => setErr((e && e.message) || 'Could not read the cameras.')), [svc]);
  React.useEffect(() => { reload(); const t = setInterval(reload, 60000); return () => clearInterval(t); }, [reload]);
  const cams = ((st && st.cameras) || []).slice().sort((a, b) => (a.zone_key || '~').localeCompare(b.zone_key || '~') || a.camera_key.localeCompare(b.camera_key));
  const alerts = (st && st.alerts) || [];
  const off = st && st.settings && !st.settings.enabled;
  const takeNow = () => { setAsked('Asking…'); svc.vision.captureNow().then(() => { setAsked('Asked. The camera box takes it within a minute.'); reload(); }).catch((e) => setAsked((e && e.message) || 'Could not ask.')); };
  const ack = (a) => svc.vision.ackAlert(a.id).then(() => { reload(); u.alerts.reloadCamera(); }).catch((e) => setErr(e.message));
  return (
    <>
      <h2 className="page">Cameras</h2>
      <p className="sub">A picture of each shelf, what the camera counts, and what it flags.</p>
      {!u.role && <Lock why="Pictures and live views only. Sign in to see what the cameras count and flag." />}
      {err && <div className="notice bad">{err}</div>}
      {off && <div className="notice">The cameras are switched off in Rack settings · Cameras. No pictures are being taken.</div>}
      <div className="toolbar">
        {cams.length > 0 && <button type="button" className="btn primary" disabled={!grow.ok || off || (st && st.capture_requested)} onClick={takeNow}>Take a picture now</button>}
        <span className="cm-state" role="status">{st && st.capture_requested && !asked ? 'A picture has been asked for.' : asked}</span>
        {u.role === 'Steward' && <a className="btn grow" href="#settings/cams">Camera settings ›</a>}
      </div>
      {cams.length > 0 && !grow.ok && <Lock why={grow.why} />}
      {alerts.length > 0 && (
        <section className="panel" aria-label="Camera alerts">
          <header><h3>Camera alerts</h3><span className="m">{alerts.length} open</span></header>
          {alerts.map((a) => (
            <div key={a.id} className={'al' + (a.acked_at ? '' : ' bad')}>
              <div className="t"><i aria-hidden="true"></i><div>{a.message}<small>{[ALERT_WORDS[a.kind] || a.kind, 'since ' + dayClock(a.opened_at),
                a.acked_at ? 'acknowledged' + (a.acked_by ? ' by ' + a.acked_by : '') : ''].filter(Boolean).join(' · ')}</small></div></div>
              {!a.acked_at && <button type="button" className="btn" disabled={!grow.ok} onClick={() => ack(a)}>Acknowledge</button>}
            </div>
          ))}
          <p className="note">An alert closes by itself when the camera sees the problem is gone.</p>
        </section>
      )}
      {st && cams.length === 0 && <section className="panel"><p className="note">{u.role === 'Steward' ? 'No cameras yet. Add one in Rack settings · Cameras.' : 'No cameras are set up yet.'}</p></section>}
      {!st && !err && <p className="note">Reading the cameras…</p>}
      {cams.map((c) => <CameraPanel key={c.camera_key} cam={c} canLog={grow.ok} shelfName={shelfName} onLogged={reload} insights={!!(st && st.insights)} />)}
    </>
  );
}

// ---- Steward: settings, cameras and tray layouts, camera boxes (Rack settings) ----------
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
const Fld = ({ k, children, wide }) => <label className={'field' + (wide ? ' wide' : '')}><span>{k}</span>{children}</label>;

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
    <Modal title={isNew ? 'New camera' : 'Edit camera'} onClose={onCancel} wide>
      <div className="grid2">
        <Fld k="Camera key"><input value={key} disabled={!isNew} onChange={(e) => setKey(e.target.value.toLowerCase())} placeholder="shelf-1" data-autofocus={isNew || undefined} /></Fld>
        <Fld k="Name"><input value={name} onChange={(e) => setName(e.target.value)} placeholder="Shelf 1 camera" /></Fld>
        <Fld k="Looks at"><select value={zone} onChange={(e) => setZone(e.target.value)}><option value="">No shelf chosen</option>{shelves.map((s) => <option key={s.key} value={s.key}>{s.name}</option>)}</select></Fld>
        <Fld k="Camera"><select value={enabled ? 'on' : 'off'} onChange={(e) => setEnabled(e.target.value === 'on')}><option value="on">On</option><option value="off">Off</option></select></Fld>
      </div>
      {isNew && <p className="note">The key is the name the camera box uses for this camera. It cannot be changed later.</p>}
      {trays.map((t, i) => (
        <div key={i} className="cm-tray">
          <div className="cm-tray-h"><span className="mono">Tray {i + 1}</span><button type="button" className="btn small" onClick={() => setTrays((ts) => ts.filter((_, j) => j !== i))}>Remove tray</button></div>
          <div className="grid2">
            <Fld k="Tray name"><input value={t.name} onChange={(e) => setTray(i, { name: e.target.value })} placeholder="Tray A" /></Fld>
            <Fld k="The camera finds it by"><select value={t.find} onChange={(e) => setTray(i, { find: e.target.value })}><option value="tags">Four corner tags</option><option value="quad">Four fixed points in the picture</option></select></Fld>
            <Fld k="Rows of pots"><input type="number" min="1" max="30" value={t.rows} onChange={(e) => setTray(i, { rows: e.target.value })} /></Fld>
            <Fld k="Pots per row"><input type="number" min="1" max="30" value={t.cols} onChange={(e) => setTray(i, { cols: e.target.value })} /></Fld>
          </div>
          <div className="cm-corners">
            {CORNERS.map((c, ci) => (t.find === 'tags'
              ? <Fld key={c} k={c + ' tag'}><input type="number" min="0" max="586" value={t.tags[ci]} onChange={(e) => setTray(i, { tags: t.tags.map((v, j) => (j === ci ? e.target.value : v)) })} /></Fld>
              : <Fld key={c} k={c + ' (across, down)'}><span className="cm-xy">
                  <input type="number" min="0" max="1" step="0.01" aria-label={c + ' across'} value={t.quad[ci * 2]} onChange={(e) => setTray(i, { quad: t.quad.map((v, j) => (j === ci * 2 ? e.target.value : v)) })} />
                  <input type="number" min="0" max="1" step="0.01" aria-label={c + ' down'} value={t.quad[ci * 2 + 1]} onChange={(e) => setTray(i, { quad: t.quad.map((v, j) => (j === ci * 2 + 1 ? e.target.value : v)) })} />
                </span></Fld>))}
          </div>
          <p className="note">{t.find === 'tags'
            ? 'Tag numbers are the AprilTag numbers printed on the tray’s four corner tags.'
            : 'Points are fractions of the picture: 0 is the left or top edge, 1 is the right or bottom edge.'}
            {' '}Pots are numbered from 1, left to right, then top to bottom: this tray has pots 1 to {intIn(t.rows, 1, 30, 1) * intIn(t.cols, 1, 30, 1)}.</p>
          {t.blocks.map((b, bi) => (
            <div key={bi} className="cm-block">
              <Fld k="Batch"><select value={b.batch_code} onChange={(e) => setBlock(i, bi, { batch_code: e.target.value })}><option value="">Choose a batch</option>{batchCodes.map((c) => <option key={c.code} value={c.code}>{c.code} · {c.species}</option>)}</select></Fld>
              <Fld k="From pot"><input type="number" min="1" value={b.from} onChange={(e) => setBlock(i, bi, { from: e.target.value })} /></Fld>
              <Fld k="To pot"><input type="number" min="1" value={b.to} onChange={(e) => setBlock(i, bi, { to: e.target.value })} /></Fld>
              <button type="button" className="btn small" onClick={() => setTray(i, { blocks: t.blocks.filter((_, j) => j !== bi) })}>Remove</button>
            </div>
          ))}
          <button type="button" className="btn small" onClick={() => setTray(i, { blocks: t.blocks.concat([{ batch_code: '', from: '', to: '' }]) })}>Add a block of pots</button>
        </div>
      ))}
      <div className="btn-row" style={{ justifyContent: 'flex-start' }}><button type="button" className="btn" onClick={() => setTrays((ts) => ts.concat([emptyTray()]))}>Add a tray</button></div>
      <p className={error ? 'err' : 'note'}>{error || (keyOk || !key ? 'A block of pots that holds one batch is counted as that batch.' : 'The key is lower-case letters, digits, - and _.')}</p>
      <div className="btn-row">
        {!isNew && <button type="button" className="btn danger" disabled={busy} onClick={() => onDelete(key)}>Remove camera</button>}
        <button type="button" className="btn" onClick={onCancel}>Cancel</button>
        <button type="button" className="btn primary" disabled={!ok || busy} onClick={submit}>{busy ? 'Saving…' : 'Save'}</button>
      </div>
    </Modal>
  );
}

// The server's own rule, checked here first: silent minutes 0 or at least
// twice the picture interval (the add-on's vision.Settings.Validate).
export function cameraSettingsErrors(v) {
  const e = {};
  if (!(v.interval_minutes >= 5 && v.interval_minutes <= 240)) e.interval_minutes = 'Between 5 and 240 minutes.';
  if (!(v.keep_days >= 1 && v.keep_days <= 365)) e.keep_days = 'Between 1 and 365 days.';
  if (!(v.plants_lost_alert >= 0 && v.plants_lost_alert <= 500)) e.plants_lost_alert = 'Between 0 and 500.';
  if (!(v.green_drop_pct >= 0 && v.green_drop_pct <= 100)) e.green_drop_pct = 'Between 0 and 100.';
  if (v.silent_minutes > 1440) e.silent_minutes = 'At most 1440 minutes (a day).';
  else if (v.silent_minutes !== 0 && v.silent_minutes < 2 * v.interval_minutes) e.silent_minutes = `0 for off, or at least ${2 * v.interval_minutes} minutes (twice the picture interval).`;
  return e;
}

export function CameraSettingsSection() {
  const u = useUnit();
  const notice = cameraAddonNotice(u.cameras);
  return notice ? <CameraAddonNotice notice={notice} /> : <CameraSettingsLive />;
}

function CameraSettingsLive() {
  const u = useUnit();
  const { svc } = u;
  const steward = gate(u.role, u.online, 'Steward');
  const [ask, confirmNode] = useConfirm();
  const [st, setSt] = React.useState(null);
  const [v, setV] = React.useState(null);
  const [msg, setMsg] = React.useState('');
  const [form, setForm] = React.useState(null);
  const [busy, setBusy] = React.useState(false);
  const [formErr, setFormErr] = React.useState('');
  const [batchCodes, setBatchCodes] = React.useState([]);
  const [boxes, setBoxes] = React.useState(null);
  const [boxName, setBoxName] = React.useState('');
  const [made, setMade] = React.useState(null);
  const [boxErr, setBoxErr] = React.useState('');
  const [shelves, shelfName] = useShelfNames();
  const isSteward = u.role === 'Steward';
  const reload = React.useCallback(() => svc.vision.status().then((r) => { setSt(r); if (r && r.settings) setV((cur) => cur && cur.__dirty ? cur : { ...r.settings }); }).catch((e) => setMsg(e.message)), [svc]);
  const reloadBoxes = React.useCallback(() => (isSteward ? svc.vision.devices().then((r) => setBoxes(r.devices || [])).catch((e) => setBoxErr(e.message)) : Promise.resolve()), [svc, isSteward]);
  React.useEffect(() => { reload(); }, [reload]);
  React.useEffect(() => { reloadBoxes(); }, [reloadBoxes]);
  React.useEffect(() => { if (isSteward) svc.batches().then((r) => setBatchCodes((r.batches || []).map((b) => ({ code: b.batch_code, species: b.species })))).catch(() => {}); }, [svc, isSteward]);

  const can = steward.ok;
  const set = (k) => (x) => { setV((p) => ({ ...p, [k]: x, __dirty: true })); setMsg(''); };
  const errs = v ? cameraSettingsErrors(v) : {};
  const dirty = !!(v && v.__dirty);
  const saveSettings = () => {
    const body = { enabled: !!v.enabled, only_when_lit: !!v.only_when_lit, interval_minutes: v.interval_minutes, keep_days: v.keep_days,
      plants_lost_alert: v.plants_lost_alert, green_drop_pct: v.green_drop_pct, silent_minutes: v.silent_minutes };
    setMsg('Saving…');
    svc.vision.saveSettings(body).then(() => { setV(null); setMsg('Saved. The camera add-on confirmed it.'); return reload(); })
      .catch((e) => setMsg((e && e.message) || 'Could not save.'));
  };
  const cams = ((st && st.cameras) || []).slice().sort((a, b) => (a.zone_key || '~').localeCompare(b.zone_key || '~') || a.camera_key.localeCompare(b.camera_key));
  const saveCamera = (key, body) => {
    setBusy(true); setFormErr('');
    svc.vision.saveCamera(key, body).then(() => { setForm(null); return reload(); })
      .catch((e) => setFormErr((e && e.message) || 'Could not save.')).finally(() => setBusy(false));
  };
  const deleteCamera = (key) => ask({
    title: 'Remove camera', danger: true, confirmLabel: 'Remove camera',
    body: `Remove the camera “${key}”? Its pictures stop being taken and its tray layout is dropped. The counts it already made are kept.`,
    onConfirm: async () => {
      setBusy(true); setFormErr('');
      try { await svc.vision.removeCamera(key); setForm(null); await reload(); u.say(`Camera ${key} removed.`); }
      catch (e) { setFormErr((e && e.message) || 'Could not remove it.'); }
      finally { setBusy(false); }
    },
  });
  const addBox = () => { setBoxErr(''); svc.vision.createDevice(boxName.trim()).then((d) => { setMade(d); setBoxName(''); reloadBoxes(); }).catch((e) => setBoxErr((e && e.message) || 'Could not add it.')); };
  const removeBox = (d) => ask({
    title: 'Remove camera box', danger: true, confirmLabel: 'Remove box',
    body: `Remove the camera box “${d.name}”? Its token stops working; you would need a new one to reconnect it.`,
    onConfirm: async () => { try { await svc.vision.removeDevice(d.id); await reloadBoxes(); u.say(`Camera box ${d.name} removed.`); } catch (e) { setBoxErr(e.message); } },
  });

  return (
    <>
      <Lock why={steward.why} />
      {!v ? <p className="note">{msg || 'Reading the camera settings…'}</p> : (
        <>
          <F first label="Cameras" hint={v.enabled ? 'Taking pictures.' : 'Switched off: no pictures are taken.'}><Switch label="Cameras" checked={!!v.enabled} onChange={set('enabled')} disabled={!can} /></F>
          <F label="A picture every" hint={errs.interval_minutes}><Num label="Minutes between pictures" value={v.interval_minutes} onChange={set('interval_minutes')} min={5} max={240} step={5} unit="min" disabled={!can} invalid={!!errs.interval_minutes} /></F>
          <F label="Take pictures"><Seg label="When to take pictures" value={!!v.only_when_lit} onChange={set('only_when_lit')} disabled={!can} options={[[true, 'While lights are on'], [false, 'Day and night']]} /></F>
          <F label="Keep every picture for" hint={errs.keep_days || 'After that, one picture a day is kept for each camera. Counts are kept for good.'}><Num label="Days to keep pictures" value={v.keep_days} onChange={set('keep_days')} min={1} max={365} unit="days" disabled={!can} invalid={!!errs.keep_days} /></F>
          <F label="Alert when a batch loses" hint={errs.plants_lost_alert || '0 turns this alert off.'}><Num label="Plants lost before an alert" value={v.plants_lost_alert} onChange={set('plants_lost_alert')} min={0} max={500} unit="plants" disabled={!can} invalid={!!errs.plants_lost_alert} /></F>
          <F label="Alert when green cover drops by" hint={errs.green_drop_pct || '0 turns this alert off.'}><Num label="Green cover drop in a day, percent" value={v.green_drop_pct} onChange={set('green_drop_pct')} min={0} max={100} unit="% a day" disabled={!can} invalid={!!errs.green_drop_pct} /></F>
          <F label="Alert when a camera is quiet for" hint={<span className={errs.silent_minutes ? 'err' : ''}>{errs.silent_minutes || `0 for off, or at least ${2 * v.interval_minutes} minutes (twice the picture interval).`}</span>}>
            <Num label="Quiet minutes before an alert" value={v.silent_minutes} onChange={set('silent_minutes')} min={0} max={1440} step={10} unit="min" disabled={!can} invalid={!!errs.silent_minutes} /></F>
          <div className="btn-row">
            <button type="button" className="btn primary" disabled={!can || !dirty || Object.keys(errs).length > 0} onClick={saveSettings}>Save camera settings</button>
            {dirty && <button type="button" className="btn" onClick={() => { setV(null); reload(); }}>Discard</button>}
            <span className="note" role="status">{msg}</span>
          </div>
        </>
      )}
      {isSteward && (
        <>
          <h4 className="mono" style={{ margin: '18px 0 4px', color: 'var(--faint)' }}>Cameras and tray layouts</h4>
          <div className="list">
            {cams.map((c) => (
              <div key={c.camera_key} className="row">
                <div>{c.name} · {shelfName(c.zone_key) || 'no shelf chosen'}<small>{[c.camera_key, c.enabled ? 'on' : 'off', ((c.layout && c.layout.trays) || []).length + (((c.layout && c.layout.trays) || []).length === 1 ? ' tray' : ' trays')].join(' · ')}</small></div>
                <div className="acts"><button type="button" className="btn" disabled={!can} onClick={() => { setFormErr(''); setForm(c); }}>Edit</button>
                  <button type="button" className="btn danger" disabled={!can} onClick={() => deleteCamera(c.camera_key)}>Remove</button></div>
              </div>
            ))}
            {st && cams.length === 0 && <p className="note">No cameras yet.</p>}
          </div>
          <div className="btn-row"><button type="button" className="btn" disabled={!can} onClick={() => { setFormErr(''); setForm('new'); }}>Add a camera</button></div>

          <h4 className="mono" style={{ margin: '18px 0 4px', color: 'var(--faint)' }}>Camera boxes</h4>
          <div className="list">
            {(boxes || []).map((d) => (
              <div key={d.id} className="row">
                <div>Camera box “{d.name}”<small>{d.last_seen_at ? 'Heard from ' + ago(d.last_seen_at) + ' (' + dayClock(d.last_seen_at) + ')' : 'Has not sent anything yet'}</small></div>
                <div className="acts"><button type="button" className="btn danger" disabled={!can} onClick={() => removeBox(d)}>Remove</button></div>
              </div>
            ))}
            {boxes && boxes.length === 0 && <p className="note">No camera box has been added. A box needs a token before it can send pictures.</p>}
          </div>
          {made && <div className="notice cm-token" role="status"><span>Token for {made.name}. Copy it into the camera box now. It is not shown again.</span><code>{made.token}</code>
            <button type="button" className="btn small" onClick={() => setMade(null)}>I have copied it</button></div>}
          <div className="btn-row">
            <label className="field" style={{ flex: '1 1 220px' }}><span>New camera box</span><input value={boxName} disabled={!can} onChange={(e) => setBoxName(e.target.value)} placeholder="Jetson on the rack" /></label>
            <button type="button" className="btn" disabled={!can || !boxName.trim()} onClick={addBox} style={{ alignSelf: 'flex-end' }}>Make a token</button>
          </div>
          {boxErr && <p className="err">{boxErr}</p>}
        </>
      )}
      {form && <CameraForm initial={form === 'new' ? null : form} shelves={shelves} batchCodes={batchCodes}
        onSave={saveCamera} onDelete={deleteCamera} onCancel={() => setForm(null)} busy={busy} error={formErr} />}
      {confirmNode}
    </>
  );
}
