// Batches (ported from design/batches.jsx, 2026-12-04): what is on the rack
// and what has happened to it. One row per batch, a dated log under each,
// the two CSV sheets of the shared batch format (docs/BATCH-FORMAT.md) and a
// printable bench sheet. Growers keep the records; a Steward can delete one.
import React from 'react';
import { useUnit, gate, Modal, Lock, useConfirm } from './ui.jsx';


// The shelves as [{ key, name }] and a name lookup by zone key.
function useShelfNames() {
  const { state } = useUnit();
  const shelves = state.shelves.map((s) => ({ key: s.zoneKey, name: 'Shelf ' + s.n }));
  return [shelves, (key) => (shelves.find((s) => s.key === key) || {}).name || ''];
}

const METHODS = [['', 'Not set'], ['direct_sow', 'Direct sow'], ['flood_tray', 'Flood tray'], ['cold_moist_strat', 'Cold moist stratification'],
  ['warm_strat', 'Warm stratification'], ['scarification', 'Scarification'], ['direct_stick', 'Direct stick'],
  ['perlite_coir', 'Perlite and coir'], ['water_rooting', 'Water rooting'], ['other', 'Other']];
const STATUSES = [['active', 'Growing'], ['rooted', 'Rooted'], ['hardening', 'Hardening off'], ['planted_out', 'Planted out'], ['failed', 'Failed'], ['archived', 'Archived']];
const EVENTS = [['counted', 'Counted'], ['sown', 'Sown'], ['germinated', 'Germinated'], ['potted_up', 'Potted up'],
  ['moved', 'Moved'], ['lost', 'Losses'], ['planted_out', 'Planted out'], ['note', 'Note']];
const EVENT_WORDS = Object.assign({ started: 'Started' }, Object.fromEntries(EVENTS));
const label = (pairs, v) => (pairs.find((p) => p[0] === v) || [v, v || 'Not set'])[1];
const today = () => { const d = new Date(); return d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0'); };
const daysSince = (iso) => { const d = new Date(iso + 'T00:00:00'); return isNaN(d) ? null : Math.max(0, Math.floor((Date.now() - d.getTime()) / 86400e3)); };
const numOrNull = (v) => (v === '' || v == null ? null : Math.max(0, parseInt(v, 10) || 0));
const Fld = ({ k, children, wide }) => <label className={'field' + (wide ? ' wide' : '')}><span>{k}</span>{children}</label>;

function BatchForm({ initial, shelves, catalog, onSave, onCancel, busy, error }) {
  const [v, setV] = React.useState(() => ({
    batch_code: '', species: '', species_code: '', source: '', started_on: today(), method: '', container: '', medium: '',
    count_started: '', zone_key: '', notes: '', status: 'active', ...(initial || {}),
    ...(initial ? { count_started: initial.count_started == null ? '' : initial.count_started, zone_key: initial.zone_key || '' } : {}),
  }));
  const set = (k) => (e) => setV((p) => ({ ...p, [k]: e.target.value }));
  const ok = v.batch_code.trim() && v.species.trim() && /^\d{4}-\d{2}-\d{2}$/.test(v.started_on);
  const submit = () => onSave({ ...v, count_started: numOrNull(v.count_started) });
  return (
    <Modal title={initial ? 'Edit batch' : 'New batch'} onClose={onCancel} wide>
      <div className="grid2">
        <Fld k="Batch code"><input value={v.batch_code} onChange={set('batch_code')} placeholder="M-07" data-autofocus={!initial || undefined} /></Fld>
        <Fld k="Date started"><input type="date" value={v.started_on} onChange={set('started_on')} /></Fld>
        <Fld k="Species" wide>
          <input value={v.species} onChange={set('species')} list="v2-bt-species" placeholder="Botanical name" />
          <datalist id="v2-bt-species">{(catalog || []).filter((s) => s.latin).map((s) => <option key={s.id || s.species} value={s.latin}>{s.species}</option>)}</datalist>
        </Fld>
        <Fld k="Seed or cutting source" wide><input value={v.source} onChange={set('source')} placeholder="A name or a section, not coordinates" /></Fld>
        <Fld k="Method"><select value={v.method} onChange={set('method')}>{METHODS.map(([k, t]) => <option key={k} value={k}>{t}</option>)}</select></Fld>
        <Fld k="Count started"><input type="number" min="0" inputMode="numeric" value={v.count_started} onChange={set('count_started')} /></Fld>
        <Fld k="Container"><input value={v.container} onChange={set('container')} placeholder="2.5 in pot" /></Fld>
        <Fld k="Medium"><input value={v.medium} onChange={set('medium')} placeholder="Coir and perlite" /></Fld>
        <Fld k="On shelf"><select value={v.zone_key} onChange={set('zone_key')}><option value="">Not on the rack</option>{shelves.map((s) => <option key={s.key} value={s.key}>{s.name}</option>)}</select></Fld>
        {initial && <Fld k="Status"><select value={v.status} onChange={set('status')}>{STATUSES.map(([k, t]) => <option key={k} value={k}>{t}</option>)}</select></Fld>}
        <Fld k="Notes" wide><input value={v.notes} onChange={set('notes')} /></Fld>
      </div>
      <p className={error ? 'err' : 'note'} style={{ marginTop: 10 }}>{error || (initial ? 'Moving it to another shelf is written to the log.' : 'The first log line is written for you.')}</p>
      <div className="btn-row">
        <button type="button" className="btn" onClick={onCancel}>Cancel</button>
        <button type="button" className="btn primary" disabled={!ok || busy} onClick={submit}>{busy ? 'Saving…' : 'Save'}</button>
      </div>
    </Modal>
  );
}

function LogForm({ batch, shelves, onAdd, busy, error }) {
  const [v, setV] = React.useState({ date: today(), event: 'counted', count: '', note: '', zone_key: batch.zone_key || '' });
  const set = (k) => (e) => setV((p) => ({ ...p, [k]: e.target.value }));
  const ok = /^\d{4}-\d{2}-\d{2}$/.test(v.date) && (v.event !== 'note' || v.note.trim()) && (v.event !== 'counted' || v.count !== '');
  const add = () => {
    const body = { date: v.date, event: v.event, count: numOrNull(v.count), note: v.note.trim() };
    if (v.event === 'moved') body.zone_key = v.zone_key;
    onAdd(body).then((done) => { if (done) setV((p) => ({ ...p, count: '', note: '' })); });
  };
  return (
    <div className="bt-logform">
      <Fld k="Date"><input type="date" value={v.date} onChange={set('date')} /></Fld>
      <Fld k="What happened"><select value={v.event} onChange={set('event')}>{EVENTS.map(([k, t]) => <option key={k} value={k}>{t}</option>)}</select></Fld>
      {v.event === 'moved'
        ? <Fld k="Moved to"><select value={v.zone_key} onChange={set('zone_key')}><option value="">Off the rack</option>{shelves.map((s) => <option key={s.key} value={s.key}>{s.name}</option>)}</select></Fld>
        : <Fld k="Alive after"><input type="number" min="0" inputMode="numeric" value={v.count} onChange={set('count')} placeholder="count" /></Fld>}
      <Fld k="Note" wide><input value={v.note} onChange={set('note')} /></Fld>
      <button type="button" className="btn primary" disabled={!ok || busy} onClick={add}>Add line</button>
      {error && <p className="err" style={{ gridColumn: '1 / -1' }}>{error}</p>}
    </div>
  );
}

function BenchSheet({ batches, shelfName }) {
  return (
    <div className="bt-print">
      <h1>Propagation Unit No. 01 · Bench sheet</h1>
      <p className="when">Short’s Field Station · printed {new Date().toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' })}</p>
      {batches.map((b) => (
        <section key={b.id}>
          <h2>{b.batch_code} · <i>{b.species}</i></h2>
          <table><tbody>
            <tr><th>Shelf</th><td>{shelfName(b.zone_key) || 'Not on the rack'}</td><th>Started</th><td>{b.started_on}</td></tr>
            <tr><th>Source</th><td>{b.source || '–'}</td><th>Method</th><td>{label(METHODS, b.method)}</td></tr>
            <tr><th>Container</th><td>{b.container || '–'}</td><th>Medium</th><td>{b.medium || '–'}</td></tr>
            <tr><th>Count</th><td>{b.count_current == null ? '–' : b.count_current} of {b.count_started == null ? '–' : b.count_started}</td><th>Status</th><td>{label(STATUSES, b.status)}</td></tr>
          </tbody></table>
          <table className="lines"><thead><tr><th>Date</th><th>What happened</th><th>Alive</th><th>Note</th></tr></thead>
            <tbody>{[0, 1, 2, 3, 4].map((i) => <tr key={i}><td>&nbsp;</td><td></td><td></td><td></td></tr>)}</tbody></table>
        </section>
      ))}
    </div>
  );
}

export function BatchesPage() {
  const u = useUnit();
  const { svc } = u;
  const [list, setList] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [open, setOpen] = React.useState(null);
  const [form, setForm] = React.useState(null);
  const [busy, setBusy] = React.useState(false);
  const [formErr, setFormErr] = React.useState('');
  const [logErr, setLogErr] = React.useState('');
  const [showDone, setShowDone] = React.useState(false);
  const [ask, confirmNode] = useConfirm();
  const grow = gate(u.role, u.online, 'Grower');
  const steward = gate(u.role, u.online, 'Steward');
  const [shelves, shelfName] = useShelfNames();

  const reload = React.useCallback(() => svc.batches().then((r) => { setList(r.batches || []); setErr(''); })
    .catch((e) => setErr((e && e.message) || 'Could not read the batches.')), [svc]);
  React.useEffect(() => { reload(); }, [reload]);

  const openBatch = (id) => svc.batch(id).then(setOpen).catch((e) => setErr(e.message));
  const save = (body) => {
    setBusy(true); setFormErr('');
    const editing = form && form.id;
    (editing ? svc.updateBatch(form.id, body) : svc.createBatch(body))
      .then((b) => { setForm(null); setOpen(b); u.say(editing ? `Batch ${b.batch_code} saved.` : `Batch ${b.batch_code} started.`); return reload(); })
      .catch((e) => setFormErr((e && e.message) || 'Could not save.'))
      .finally(() => setBusy(false));
  };
  const addLine = (body) => {
    setBusy(true); setLogErr('');
    return svc.logBatch(open.id, body)
      .then((b) => { setOpen(b); reload(); return true; })
      .catch((e) => { setLogErr((e && e.message) || 'Could not add the line.'); return false; })
      .finally(() => setBusy(false));
  };
  const remove = (b) => ask({
    title: 'Delete batch', danger: true, confirmLabel: 'Delete batch',
    body: `Delete batch ${b.batch_code} (${b.species}) and its whole log? This cannot be undone. Export the CSV sheets first if you want a copy.`,
    onConfirm: async () => {
      try { await svc.removeBatch(b.id); setOpen(null); await reload(); u.say(`Batch ${b.batch_code} deleted.`); }
      catch (e) { setErr((e && e.message) || 'Could not delete the batch.'); }
    },
  });

  const done = (b) => ['planted_out', 'failed', 'archived'].includes(b.status);
  const rows = (list || []).filter((b) => showDone || !done(b));
  const hidden = (list || []).length - rows.length;

  return (
    <div className="bt-print-host">
      <h2 className="page">Batches</h2>
      <p className="sub">What is on the rack, where it came from, and what has happened to it.</p>
      {!u.role && <Lock why="Read-only. Sign in to export or print; sign in as a Grower to keep the records." />}
      {u.role && !grow.ok && <Lock why={grow.why} />}
      <div className="toolbar">
        <button type="button" className="btn primary" disabled={!grow.ok} onClick={() => { setFormErr(''); setForm({}); }}>New batch</button>
        {u.role && <a className="btn" href={svc.exportUrls.batches} download>Batches CSV</a>}
        {u.role && <a className="btn" href={svc.exportUrls.log} download>Log CSV</a>}
        {u.role && <button type="button" className="btn" disabled={!rows.length} onClick={() => window.print()}>Print bench sheet</button>}
      </div>
      {err && <div className="notice bad" role="alert">{err}</div>}
      <section className="panel" aria-labelledby="bt-h">
        <header><h3 id="bt-h">{showDone ? 'All batches' : 'Growing now'}</h3><span className="m">{list == null ? 'Reading…' : rows.length + (rows.length === 1 ? ' batch' : ' batches')}</span></header>
        {list != null && rows.length === 0 && <p className="note">{grow.ok ? 'No batches yet. Start one with New batch.' : 'No batches recorded yet.'}</p>}
        {rows.map((b) => {
          const d = daysSince(b.started_on);
          const isOpen = open && open.id === b.id;
          return (
            <button type="button" key={b.id} className="rowbtn" aria-expanded={isOpen} onClick={() => (isOpen ? setOpen(null) : openBatch(b.id))}>
              <span><b>{b.batch_code}</b> · <i>{b.species}</i>
                <small>{[shelfName(b.zone_key) || 'Not on the rack', label(STATUSES, b.status), d == null ? '' : 'day ' + d, b.source].filter(Boolean).join(' · ')}</small></span>
              <span className="count">{b.count_current == null ? '–' : b.count_current}<span>{b.count_started == null ? '' : ' of ' + b.count_started}</span></span>
            </button>
          );
        })}
        {(hidden > 0 || showDone) && <div className="btn-row"><button type="button" className="btn small" onClick={() => setShowDone(!showDone)}>{showDone ? 'Hide finished batches' : `Show ${hidden} finished ${hidden === 1 ? 'batch' : 'batches'}`}</button></div>}
      </section>

      {open && (
        <section className="panel" aria-labelledby="bt-log-h">
          <header><h3 id="bt-log-h">{open.batch_code} · log</h3>
            <span className="btn-row" style={{ marginTop: 0 }}>
              <button type="button" className="btn small" disabled={!grow.ok} onClick={() => { setFormErr(''); setForm(open); }}>Edit batch</button>
              <button type="button" className="btn small danger" disabled={!steward.ok} title={steward.ok ? '' : steward.why} onClick={() => remove(open)}>Delete batch<span className="new">new</span></button>
            </span></header>
          {!steward.ok && u.role && <p className="why">Deleting a batch: {steward.why}</p>}
          <div className="bt-facts">
            {[['Source', open.source], ['Method', open.method && label(METHODS, open.method)], ['Container', open.container], ['Medium', open.medium], ['Notes', open.notes]]
              .filter((f) => f[1]).map(([k, val]) => <span key={k}><b>{k}</b> {val}</span>)}
          </div>
          {(open.log || []).map((e) => (
            <div key={e.id} className="bt-line">
              <span className="d">{e.date}</span>
              <span className="e">{EVENT_WORDS[e.event] || e.event}{e.event === 'moved' || e.event === 'started' ? ' · ' + (shelfName(e.zone_key) || 'off the rack') : ''}</span>
              <span className="c">{e.count == null ? '' : e.count + ' alive'}</span>
              <span className="n">{e.note}</span>
            </div>
          ))}
          {grow.ok && <LogForm key={open.id} batch={open} shelves={shelves} onAdd={addLine} busy={busy} error={logErr} />}
        </section>
      )}

      {form && <BatchForm initial={form.id ? form : null} shelves={shelves} catalog={u.state.species} onSave={save} onCancel={() => setForm(null)} busy={busy} error={formErr} />}
      <BenchSheet batches={rows} shelfName={shelfName} />
      {confirmNode}
    </div>
  );
}
