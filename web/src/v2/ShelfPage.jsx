// One shelf's settings (docs/design-handoff/v2/e-shelf.html): plants and
// profile, watering, comfort ranges, the shelf itself, and its history.
// Saving writes the zone (PATCH) and its moisture rule (PUT) through
// useUnitState.assign, as the old Edit Shelf modal did.
import React from 'react';
import { useUnit, gate, Switch, Num, Seg, Sec, F, Lock, useConfirm, shelfLabel, clockOf } from './ui.jsx';
import { Tank } from './RackPage.jsx';

const STAGES = ['Seeds', 'Seedlings', 'Cuttings', 'Trimmings', 'Suckers', 'Saplings'];
export const MAX_SPECIES = 12;

// `catalog` is the species register (useUnitState's state.species).
const catFor = (catalog, name) => (catalog || []).find((c) => c.species.toLowerCase() === String(name || '').toLowerCase());
const latinOf = (c) => (c ? (c.latin || (c.tag ? c.tag.charAt(0) + c.tag.slice(1).toLowerCase() : '')) : '');

// The form's starting point, from the live shelf (or catalog defaults for an
// empty bay).
export function toForm(s, catalog) {
  const raw = s.raw || {};
  const list = (raw.speciesList && raw.speciesList.length ? raw.speciesList : []).map((x) => ({ name: x.name, latin: x.latin || '' }));
  const c = catFor(catalog, list[0] && list[0].name) || {};
  const assigned = !!s.assigned;
  return {
    speciesList: list,
    stage: raw.stage || '',
    profileId: raw.profileId || 0,
    lo: s.hasRule === false || !assigned ? (c.lo || s.lo || 20) : s.lo,
    hi: s.hasRule === false || !assigned ? (c.hi || s.hi || 35) : s.hi,
    durMin: raw.durMin || 5,
    drainMin: raw.drainMin != null ? raw.drainMin : 5,
    coolMin: raw.minIntervalMin != null ? raw.minIntervalMin : 240,
    // 0 here means no daily cap (the rule stores null).
    maxCycles: raw.ruleEnabled == null ? 4 : (raw.maxCycles == null ? 0 : raw.maxCycles),
    purgeAfterMin: raw.purgeAfterMin != null ? raw.purgeAfterMin : 60,
    purgeSec: raw.purgeSec != null ? raw.purgeSec : 60,
    offlineBehavior: raw.offlineBehavior || 'lockout',
    ruleEnabled: raw.ruleEnabled == null ? true : raw.ruleEnabled,
    tempLo: raw.tempLo != null ? raw.tempLo : (assigned ? 0 : c.tempLo || 68),
    tempHi: raw.tempHi != null ? raw.tempHi : (assigned ? 0 : c.tempHi || 78),
    ecLo: raw.ecLo != null ? raw.ecLo : (assigned ? 0 : c.ecLo || 500),
    ecHi: raw.ecHi != null ? raw.ecHi : (assigned ? 0 : c.ecHi || 1500),
  };
}

export function validate(v) {
  const e = {};
  if (!v.speciesList.length) e.speciesList = 'Add at least one plant.';
  if (v.speciesList.length > MAX_SPECIES) e.speciesList = `A shelf can list at most ${MAX_SPECIES} plants.`;
  if (!(v.lo >= 1 && v.hi <= 99 && v.lo < v.hi)) e.band = 'The low mark must be below the high mark.';
  const pair = (lo, hi) => !(lo > 0 && hi > 0 && lo >= hi);
  if (!pair(v.tempLo, v.tempHi)) e.temp = 'The low end must be below the high end.';
  if (!pair(v.ecLo, v.ecHi)) e.ec = 'The low end must be below the high end.';
  return e;
}

const settingsOf = (v) => ({
  moisture: { trigger_below: v.lo, recovered_above: v.hi, run_duration_seconds: v.durMin * 60, drain_seconds: v.drainMin * 60,
    purge_delay_seconds: v.purgeAfterMin * 60, purge_seconds: v.purgeSec,
    minimum_interval_minutes: v.coolMin, max_cycles_per_day: v.maxCycles || null },
  ec: { min: v.ecLo, max: v.ecHi }, temp: { min: v.tempLo, max: v.tempHi },
});

function Sparkline({ sensorKey, lo, hi, hasRule }) {
  const { svc } = useUnit();
  const [pts, setPts] = React.useState(null);
  React.useEffect(() => {
    if (!sensorKey) { setPts([]); return undefined; }
    let alive = true;
    svc.series(sensorKey, new Date(Date.now() - 7 * 86400e3).toISOString(), 'hour')
      .then((r) => { if (alive) setPts((r.points || []).filter((a) => a.avg_value != null).map((a) => [new Date(a.hour_start).getTime(), a.avg_value])); })
      .catch(() => { if (alive) setPts([]); });
    return () => { alive = false; };
  }, [sensorKey, svc]);
  if (!pts || pts.length < 2) return <div className="note">{pts ? 'No readings this week yet.' : 'Reading the week…'}</div>;
  const t0 = pts[0][0], t1 = pts[pts.length - 1][0];
  const vmax = Math.max(hi || 0, ...pts.map((p) => p[1])) * 1.15, vmin = 0;
  const X = (t) => ((t - t0) / Math.max(1, t1 - t0)) * 230;
  const Y = (v) => 46 - ((v - vmin) / (vmax - vmin || 1)) * 46;
  const d = pts.map((p, i) => (i ? 'L' : 'M') + X(p[0]).toFixed(1) + ' ' + Y(p[1]).toFixed(1)).join(' ');
  return (
    <>
      <svg className="spark" viewBox="0 0 230 46" preserveAspectRatio="none" role="img" aria-label={`Soil moisture over the last 7 days, from ${Math.round(Math.min(...pts.map((p) => p[1])))}% to ${Math.round(Math.max(...pts.map((p) => p[1])))}%`}>
        {hasRule !== false && <rect x="0" y={Y(hi)} width="230" height={Math.max(1, Y(lo) - Y(hi))} />}
        <path d={d} />
      </svg>
      <div className="mono" style={{ color: 'var(--faint)', marginTop: 4 }}>Soil · last 7 days</div>
    </>
  );
}

function AddPlant({ onAdd, onCancel, taken, catalog }) {
  const [pick, setPick] = React.useState('');
  const [typed, setTyped] = React.useState(null);
  const cat = (catalog || []).filter((c) => !taken.includes(c.species.toLowerCase()));
  const add = () => {
    if (typed) { const n = typed.name.trim(); if (n) onAdd({ name: n, latin: typed.latin.trim() }); return; }
    const c = cat.find((x) => x.species === pick);
    if (c) onAdd({ name: c.species, latin: latinOf(c) });
  };
  return (
    <div className="grid2" style={{ marginTop: 10 }}>
      {!typed ? (
        <label className="field wide"><span>From the species list</span>
          <select value={pick} onChange={(e) => { if (e.target.value === '__type') setTyped({ name: '', latin: '' }); else setPick(e.target.value); }} data-autofocus>
            <option value="">Choose a plant…</option>
            {cat.map((c) => <option key={c.species} value={c.species}>{c.species} ({latinOf(c)})</option>)}
            <option value="__type">Not on the list: type a name…</option>
          </select></label>
      ) : (
        <>
          <label className="field"><span>Common name</span><input value={typed.name} onChange={(e) => setTyped({ ...typed, name: e.target.value })} maxLength={80} autoFocus /></label>
          <label className="field"><span>Latin name (if known)</span><input value={typed.latin} onChange={(e) => setTyped({ ...typed, latin: e.target.value })} maxLength={120} /></label>
        </>
      )}
      <div className="btn-row" style={{ gridColumn: '1 / -1', marginTop: 0 }}>
        <button type="button" className="btn primary" onClick={add} disabled={typed ? !typed.name.trim() || taken.includes(typed.name.trim().toLowerCase()) : !pick}>Add</button>
        <button type="button" className="btn" onClick={onCancel}>Cancel</button>
      </div>
    </div>
  );
}

const SECTIONS = [['plants', 'Plants and profile', 'Steward'], ['water', 'Watering', 'Steward'], ['targets', 'Comfort ranges', 'Steward'], ['shelf', 'This shelf', 'Steward'], ['hist', 'History and charts', '']];

export function ShelfPage({ n, section }) {
  const u = useUnit();
  const { state, actions, svc } = u;
  const shelves = state.shelves;
  const s = shelves.find((x) => x.n === n) || shelves[0];
  const steward = gate(u.role, u.online, 'Steward');
  const can = steward.ok;
  const [ask, confirmNode] = useConfirm();

  const catalog = state.species;
  const baseline = React.useMemo(() => (s ? toForm(s, catalog) : null), [s && JSON.stringify([s.raw, s.lo, s.hi, s.hasRule, s.assigned]), catalog.length]); // eslint-disable-line react-hooks/exhaustive-deps
  const [v, setV] = React.useState(baseline);
  const [saving, setSaving] = React.useState(false);
  const [msg, setMsg] = React.useState(null);
  const [adding, setAdding] = React.useState(false);
  const dirtyKeys = v && baseline ? Object.keys(v).filter((k) => JSON.stringify(v[k]) !== JSON.stringify(baseline[k])) : [];
  const dirty = dirtyKeys.length > 0;
  const lastN = React.useRef(s && s.n);
  React.useEffect(() => {
    // A new shelf always loads; the same shelf reloads only when nothing is being edited.
    if (!s) return;
    if (lastN.current !== s.n || !dirty) { setV(baseline); if (lastN.current !== s.n) { setMsg(null); setAdding(false); } lastN.current = s.n; }
  }, [baseline, s && s.n]); // eslint-disable-line react-hooks/exhaustive-deps
  React.useEffect(() => {
    if (section) { const el = document.getElementById(section); if (el) el.scrollIntoView({ block: 'start' }); }
  }, [section, s && s.n]);

  // Profiles for the first plant, when it is on the species list.
  const first = v && v.speciesList[0];
  const c0 = first ? catFor(catalog, first.name) : null;
  const speciesId = c0 && c0.id ? c0.id : '';
  const [profiles, setProfiles] = React.useState([]);
  const loadProfiles = React.useCallback(() => {
    if (!speciesId) { setProfiles([]); return Promise.resolve(); }
    return svc.profiles.list(speciesId).then((l) => setProfiles(l || [])).catch(() => setProfiles([]));
  }, [speciesId, svc]);
  React.useEffect(() => { loadProfiles(); }, [loadProfiles]);
  const [profName, setProfName] = React.useState(null);
  const [profMsg, setProfMsg] = React.useState('');

  if (!s || !v) return <p className="note" style={{ marginTop: 24 }}>No shelves are set up on this unit.</p>;

  const set = (k) => (x) => { setV((p) => ({ ...p, [k]: x })); setMsg(null); };
  const errs = validate(v);
  const okToSave = !Object.keys(errs).length;
  const vacant = !s.assigned;
  const applied = profiles.find((p) => p.id === v.profileId);

  const applyProfile = (id) => {
    if (!id) { set('profileId')(0); return; }
    const p = profiles.find((x) => x.id === id);
    if (!p) return;
    const m = (p.settings || {}).moisture || {};
    setV((cur) => ({
      ...cur, profileId: p.id, stage: p.stage || cur.stage,
      lo: m.trigger_below != null ? Math.round(m.trigger_below) : cur.lo,
      hi: m.recovered_above != null ? Math.round(m.recovered_above) : cur.hi,
      durMin: m.run_duration_seconds != null ? Math.max(1, Math.round(m.run_duration_seconds / 60)) : cur.durMin,
      drainMin: m.drain_seconds != null ? Math.round(m.drain_seconds / 60) : cur.drainMin,
      purgeAfterMin: m.purge_delay_seconds != null ? Math.round(m.purge_delay_seconds / 60) : cur.purgeAfterMin,
      purgeSec: m.purge_seconds != null ? m.purge_seconds : cur.purgeSec,
      coolMin: m.minimum_interval_minutes != null ? m.minimum_interval_minutes : cur.coolMin,
      maxCycles: m.max_cycles_per_day !== undefined ? (m.max_cycles_per_day || 0) : cur.maxCycles,
      ecLo: p.settings && p.settings.ec ? p.settings.ec.min : cur.ecLo, ecHi: p.settings && p.settings.ec ? p.settings.ec.max : cur.ecHi,
      tempLo: p.settings && p.settings.temp ? p.settings.temp.min : cur.tempLo, tempHi: p.settings && p.settings.temp ? p.settings.temp.max : cur.tempHi,
    }));
    setProfMsg(`Filled in from “${p.name}”. Save changes to put it on the shelf.`);
  };
  const saveNewProfile = async () => {
    const name = (profName || '').trim();
    if (!name) return;
    try {
      const p = await svc.profiles.save({ species_id: speciesId, stage: v.stage, name, settings: settingsOf(v) });
      await loadProfiles(); set('profileId')(p.id); setProfName(null); setProfMsg(`Saved the profile “${name}”.`);
    } catch (e) { setProfMsg(e.message || 'Could not save the profile.'); }
  };
  const updateProfile = async () => {
    try { await svc.profiles.update(applied.id, { name: applied.name, stage: v.stage, settings: settingsOf(v) }); await loadProfiles(); setProfMsg(`Updated “${applied.name}”.`); }
    catch (e) { setProfMsg(e.message || 'Could not update the profile.'); }
  };
  const deleteProfile = () => ask({
    title: 'Delete profile', danger: true, confirmLabel: 'Delete profile',
    body: `Delete the profile “${applied.name}”? Shelves using it keep their settings.`,
    onConfirm: async () => {
      try { await svc.profiles.remove(applied.id); if (v.profileId === applied.id) set('profileId')(0); await loadProfiles(); setProfMsg(`Deleted “${applied.name}”.`); }
      catch (e) { setProfMsg(e.message || 'Could not delete the profile.'); }
    },
  });

  const save = async () => {
    if (!okToSave || saving) return;
    setSaving(true); setMsg(null);
    const list = v.speciesList;
    const ok = await actions.assign(s.zoneKey, {
      speciesList: list,
      lo: v.lo, hi: v.hi, durMin: v.durMin, drainMin: v.drainMin, purgeAfterMin: v.purgeAfterMin, purgeSec: v.purgeSec,
      ecLo: v.ecLo, ecHi: v.ecHi, tempLo: v.tempLo, tempHi: v.tempHi,
      // 0 on the form is no daily cap.
      minIntervalMin: v.coolMin, maxCycles: v.maxCycles || null, noDailyCap: !v.maxCycles,
      speciesId, profileId: applied ? applied.id : 0, profileName: applied ? applied.name : '', stage: v.stage,
      enabled: vacant ? true : s.active, ruleEnabled: v.ruleEnabled, offlineBehavior: v.offlineBehavior,
    });
    setSaving(false);
    if (ok === true) { setMsg({ ok: true, text: vacant ? `${shelfLabel(s.n)} is planted and on. The controller saved it.` : 'Saved. The controller confirmed every change.' }); }
    else if (ok === 'partial') setMsg({ ok: false, text: 'The plants and ranges saved, but the watering rule did not. See the message below and try again.' });
    else setMsg({ ok: false, text: 'Nothing was saved. See the message below.' });
  };

  const toggleEnabled = () => ask(s.active
    ? { title: `Pause ${shelfLabel(s.n)}`, confirmLabel: 'Pause shelf', body: `Pause ${shelfLabel(s.n)}? Its probe readings are ignored and no soak will start until you turn it back on.`,
      onConfirm: async () => { if (await actions.setShelfEnabled(s.zoneKey, false)) u.say(`${shelfLabel(s.n)} is paused. The controller confirmed it.`); } }
    : { title: `Turn ${shelfLabel(s.n)} back on`, confirmLabel: 'Turn back on', body: `Turn ${shelfLabel(s.n)} back on? Its probe is read again and it waters by its own rule.`,
      onConfirm: async () => { if (await actions.setShelfEnabled(s.zoneKey, true)) u.say(`${shelfLabel(s.n)} is back on. The controller confirmed it.`); } });
  const clearBay = () => ask({
    title: `Clear ${shelfLabel(s.n)}`, danger: true, confirmLabel: 'Clear bay',
    body: `Clear ${shelfLabel(s.n)}? The plants and their settings are removed from this bay and it is switched off. Batches keep their own history.`,
    onConfirm: async () => { if (await actions.unassign(s.zoneKey)) u.say(`${shelfLabel(s.n)} is cleared. The controller confirmed it.`); },
  });

  const title = vacant ? `${shelfLabel(s.n)} · empty bay` : `${shelfLabel(s.n)} · ${v.speciesList.slice(0, 2).map((x) => x.name).join(' + ') || s.species}`;
  const subBits = s.active ? [s.probe ? `Soil ${s.moisture}%` + (s.hasRule === false ? '' : ` (target ${s.lo}–${s.hi})`) : 'No soil reading', s.temp > 0 ? `roots ${s.temp}°F` : '', s.ec != null ? `EC ${s.ec}` : '',
    s.lastWater && s.lastWater !== '—' ? `last watered ${s.lastWaterDate} ${s.lastWater}` : ''] : [vacant ? 'Nothing planted. Fill in the plants and settings, then save to turn it on.' : 'Paused. Nothing waters it.'];
  const chip = (id, label) => <a key={id} href={`#shelf-${Number(s.n)}/${id}`} onClick={(e) => { e.preventDefault(); const el = document.getElementById(id); if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' }); }}>{label}</a>;
  const sections = SECTIONS.filter(([id]) => !(vacant && id === 'shelf'));
  const mband = (x) => Math.max(0, Math.min(100, x));

  return (
    <>
      <a className="back" href="#rack">← Rack</a>
      <h2 className="page">{title}</h2>
      <p className="sub">{subBits.filter(Boolean).join(' · ')}</p>
      <nav className="shelfpick" aria-label="Shelves">
        {shelves.map((x) => <a key={x.n} href={`#shelf-${Number(x.n)}`} aria-current={x.n === s.n ? 'page' : undefined}>{shelfLabel(x.n)}{x.assigned ? '' : ' · empty'}</a>)}
      </nav>
      <nav className="tocchips" aria-label="On this page">{sections.map(([id, label]) => chip(id, label.split(' ')[0] === 'History' ? 'History' : label.replace(' and profile', '')))}</nav>
      <div className="layout">
        <aside>
          {s.active && (
            <div className="side">
              <div className="row"><Tank s={s} small />
                <div className="vals"><div>Soil <b>{s.probe ? s.moisture + '%' : '–'}</b></div><div>{s.hasRule === false ? 'No target' : `Target ${s.lo}–${s.hi}`}</div>
                  <div>Roots <b>{s.temp > 0 ? s.temp + '°F' : '–'}</b></div><div>EC <b>{s.ec != null ? s.ec : '–'}</b></div></div></div>
              <Sparkline sensorKey={s.sensorKey} lo={s.lo} hi={s.hi} hasRule={s.hasRule} />
            </div>
          )}
          <nav className="toc" aria-label="On this page">
            {sections.map(([id, label, r]) => <a key={id} href={`#shelf-${Number(s.n)}/${id}`} onClick={(e) => { e.preventDefault(); document.getElementById(id).scrollIntoView({ behavior: 'smooth', block: 'start' }); }}>{label}{r && <span className="role">{r}</span>}</a>)}
          </nav>
        </aside>

        <div>
          <Lock why={steward.why} >{!u.role && u.online ? <button type="button" className="btn small" onClick={u.openSignIn}>Sign in</button> : null}</Lock>

          <Sec id="plants" title="Plants and profile" tag="Steward" intro="What is growing here. Picking a profile fills every setting below; you can still change any of them.">
            <F label="Plants on this shelf" hint={`Up to ${MAX_SPECIES}. The first two show on the rack. The first one sets the profile list.`} />
            <div className="chips" style={{ marginBottom: 6 }}>
              {v.speciesList.map((x, i) => (
                <span key={x.name} className={'chip' + (i < 2 ? ' first' : '')}>
                  <span>{x.name}{x.latin ? <> <i>{x.latin}</i></> : null}</span>
                  <button type="button" className="x" disabled={!can} aria-label={`Remove ${x.name}`} onClick={() => set('speciesList')(v.speciesList.filter((y) => y.name !== x.name))}>×</button>
                </span>
              ))}
              {!adding && v.speciesList.length < MAX_SPECIES && <button type="button" className="add" disabled={!can} onClick={() => setAdding(true)}>+ Add a plant</button>}
            </div>
            {errs.speciesList && <p className="err">{errs.speciesList}</p>}
            {adding && <AddPlant catalog={catalog} taken={v.speciesList.map((x) => x.name.toLowerCase())} onCancel={() => setAdding(false)}
              onAdd={(x) => { set('speciesList')(v.speciesList.concat([x])); setAdding(false); }} />}
            <F label="Stage" hint="Seeds, cuttings and so on. Custom lets you type one.">
              <select className="sel" disabled={!can} aria-label="Stage" value={STAGES.includes(v.stage) || !v.stage ? v.stage : '__custom'}
                onChange={(e) => set('stage')(e.target.value === '__custom' ? (STAGES.includes(v.stage) || !v.stage ? 'Custom' : v.stage) : e.target.value)}>
                <option value="">None</option>
                {STAGES.map((x) => <option key={x} value={x}>{x}</option>)}
                <option value="__custom">Custom…</option>
              </select>
              {v.stage && !STAGES.includes(v.stage) && <input className="txt" style={{ maxWidth: 220 }} disabled={!can} aria-label="Custom stage" value={v.stage === 'Custom' ? '' : v.stage} placeholder="Air layers" onChange={(e) => set('stage')(e.target.value || 'Custom')} />}
            </F>
            <F label="Profile" hint={speciesId ? (profiles.length ? `Saved settings for ${first.name}.` : `No saved profiles for ${first.name} yet.`) : 'Profiles need a first plant from the species list.'}>
              <select className="sel" aria-label="Profile" disabled={!can || !speciesId} value={v.profileId || 0} onChange={(e) => applyProfile(Number(e.target.value))}>
                <option value={0}>Custom (the settings below)</option>
                {profiles.map((p) => <option key={p.id} value={p.id}>{p.stage && !p.name.includes(p.stage) ? p.stage + ' · ' + p.name : p.name}</option>)}
              </select>
            </F>
            {profName == null ? (
              <div className="btn-row">
                <button type="button" className="btn" disabled={!can || !speciesId || !okToSave} onClick={() => { setProfMsg(''); setProfName(`${first.name}${v.stage ? ' · ' + v.stage : ''}`); }}>Save as new profile</button>
                <button type="button" className="btn" disabled={!can || !applied || !okToSave} onClick={updateProfile}>{applied ? `Update “${applied.name}”` : 'Update this profile'}</button>
                <button type="button" className="btn danger" disabled={!can || !applied} onClick={deleteProfile}>Delete profile<span className="new">new</span></button>
              </div>
            ) : (
              <div className="btn-row">
                <label className="field" style={{ flex: '1 1 220px' }}><span>Name for the new profile</span><input value={profName} onChange={(e) => setProfName(e.target.value)} autoFocus /></label>
                <button type="button" className="btn primary" disabled={!profName.trim()} onClick={saveNewProfile}>Save profile</button>
                <button type="button" className="btn" onClick={() => setProfName(null)}>Cancel</button>
              </div>
            )}
            {profMsg && <p className="note" role="status">{profMsg}</p>}
          </Sec>

          <Sec id="water" title="Watering" tag="Steward" intro="The shelf is soaked when the soil drops below the low mark, and the pump rests once it is back above the high mark.">
            <F stack label="Soil moisture target" hint={`Water below ${v.lo}% · rest above ${v.hi}%`}>
              <div style={{ width: '100%' }}>
                <div className="mband" aria-hidden="true">
                  <span className="track"></span>
                  <span className="fill" style={{ left: mband(v.lo) + '%', width: Math.max(0, mband(v.hi) - mband(v.lo)) + '%' }}></span>
                  <span className="knob" style={{ left: mband(v.lo) + '%' }}></span><span className="knob" style={{ left: mband(v.hi) + '%' }}></span>
                  {s.probe && <span className="nowm" style={{ left: mband(s.moisture) + '%' }} data-l={`now ${s.moisture}%`}></span>}
                </div>
                <div className="scale" aria-hidden="true"><span>0%</span><span>25</span><span>50</span><span>75</span><span>100%</span></div>
                <div className="range" style={{ marginTop: 10 }}>
                  <span className="dim" style={{ fontSize: 14 }}>Water below</span>
                  <Num label="Water below, percent" value={v.lo} onChange={set('lo')} min={1} max={98} unit="%" disabled={!can} invalid={!!errs.band} />
                  <span className="dim" style={{ fontSize: 14 }}>rest above</span>
                  <Num label="Rest above, percent" value={v.hi} onChange={set('hi')} min={2} max={99} unit="%" disabled={!can} invalid={!!errs.band} />
                </div>
                {errs.band && <p className="err">{errs.band}</p>}
              </div>
            </F>
            <F label="Soak length" hint="How long the pump runs each time."><Num label="Soak length, minutes" value={v.durMin} onChange={set('durMin')} min={1} max={30} unit="min" disabled={!can} /></F>
            <F label="Drain back" hint="Valve open, pump off, after the soak."><Num label="Drain back, minutes" value={v.drainMin} onChange={set('drainMin')} min={0} max={60} unit="min" disabled={!can} /></F>
            <F label="Rest between soaks" isNew hint="The shortest gap before this shelf can water again. 0 means no wait."><Num label="Rest between soaks, minutes" value={v.coolMin} onChange={set('coolMin')} min={0} max={1440} step={15} unit="min" disabled={!can} /></F>
            <F label="Most soaks in a day" isNew hint="A ceiling, so a bad probe cannot flood the tray. 0 means no limit."><Num label="Most soaks in a day" value={v.maxCycles} onChange={set('maxCycles')} min={0} max={48} unit="a day" disabled={!can} /></F>
            <F label="Purge after draining" hint="Wait this long, then flush the tray once. A purge valve time of 0 turns purge off."><Num label="Purge after draining, minutes" value={v.purgeAfterMin} onChange={set('purgeAfterMin')} min={0} max={1440} step={5} unit="min" disabled={!can} /></F>
            <F label="Purge valve open" hint="How long the flush runs."><Num label="Purge valve open, seconds" value={v.purgeSec} onChange={set('purgeSec')} min={0} max={600} step={5} unit="sec" disabled={!can} /></F>
            <F label="If the soil probe stops reporting" isNew hint="Lock the shelf out until the probe is back, or keep going on schedule.">
              <Seg label="If the soil probe stops reporting" value={v.offlineBehavior} onChange={set('offlineBehavior')} disabled={!can} options={[['lockout', 'Lock out'], ['ignore', 'Keep going']]} />
            </F>
            <F label="Automatic watering for this shelf" isNew hint="Off: this shelf only waters when someone presses Water now.">
              <Switch label="Automatic watering for this shelf" checked={v.ruleEnabled} onChange={set('ruleEnabled')} disabled={!can} />
            </F>
          </Sec>

          <Sec id="targets" title="Comfort ranges" tag="Steward" intro="For watching only: the rack does not heat or feed. Readings outside these ranges are flagged. Leave a side at 0 to skip it.">
            <F label="Root zone temperature" hint={s.temp > 0 ? `Now ${s.temp}°F` : 'No reading now'}>
              <Num label="Root temperature low end" value={v.tempLo} onChange={set('tempLo')} min={0} max={110} disabled={!can} invalid={!!errs.temp} /> to
              <Num label="Root temperature high end" value={v.tempHi} onChange={set('tempHi')} min={0} max={110} unit="°F" disabled={!can} invalid={!!errs.temp} />
            </F>
            {errs.temp && <p className="err">{errs.temp}</p>}
            <F label="Salts in the soil (EC)" hint={s.ec != null ? `Now ${s.ec} µS/cm` : 'No reading now'}>
              <Num label="EC low end" value={v.ecLo} onChange={set('ecLo')} min={0} max={5000} step={50} disabled={!can} invalid={!!errs.ec} /> to
              <Num label="EC high end" value={v.ecHi} onChange={set('ecHi')} min={0} max={5000} step={50} unit="µS" disabled={!can} invalid={!!errs.ec} />
            </F>
            {errs.ec && <p className="err">{errs.ec}</p>}
          </Sec>

          {!vacant && (
            <Sec id="shelf" title="This shelf" tag="Steward">
              <F label={s.active ? 'Pause this shelf' : 'This shelf is paused'} hint={s.active ? 'Ignores its probe and never waters it. Plants and settings stay.' : 'Its probe is ignored and nothing waters it.'}>
                <button type="button" className="btn" disabled={!can} onClick={toggleEnabled}>{s.active ? 'Pause shelf' : 'Turn back on'}</button>
              </F>
              <F label="Clear the bay" hint={`Removes the plants and settings from ${shelfLabel(s.n)}.`}>
                <button type="button" className="btn danger" disabled={!can} onClick={clearBay}>Clear bay</button>
              </F>
              {s.purgeDue && s.purgeDue.at && <p className="note">A tray purge is due at {clockOf(s.purgeDue.at)}.</p>}
            </Sec>
          )}

          <Sec id="hist" title="History and charts" intro="Soil, root temperature and EC for this shelf over 24 hours, 7 days, 30 days or the season, with each watering marked, plus how much of the time it stayed in range.">
            <div className="btn-row" style={{ marginTop: 0 }}><a className="btn" href={`#history-${Number(s.n)}`}>Open charts for {shelfLabel(s.n)} ›</a></div>
          </Sec>

          {can && (
            <div className="savebar">
              <span className="note" role="status">{msg ? <span className={msg.ok ? 'okmsg' : 'err'}>{msg.text}</span>
                : dirty ? `${dirtyKeys.length} ${dirtyKeys.length === 1 ? 'change' : 'changes'} not saved` : vacant ? 'Fill in the plants, then save to turn the shelf on.' : 'No changes'}</span>
              <button type="button" className="btn" disabled={!dirty || saving} onClick={() => { setV(baseline); setMsg(null); }}>Discard</button>
              <button type="button" className="btn primary" disabled={(!dirty && !vacant) || !okToSave || saving} onClick={save}>{saving ? 'Saving…' : vacant ? 'Plant and turn on' : 'Save changes'}</button>
            </div>
          )}
        </div>
      </div>
      {confirmNode}
    </>
  );
}
