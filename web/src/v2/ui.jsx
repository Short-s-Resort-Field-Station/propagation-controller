// Small parts every v2 screen shares: the rocker switch, a number stepper,
// a segmented choice, modal and confirm dialogs that keep focus inside and
// close with Escape, section and field rows, and the role gate.
import React from 'react';

export const UnitCtx = React.createContext(null);
export const useUnit = () => React.useContext(UnitCtx);

// ---- roles -----------------------------------------------------------------
// Backend roles viewer / operator / admin read as Viewer / Grower / Steward.
// Reads are public; the gate mirrors the API's own rules (internal/api/auth.go
// mutationRole): Grower+ runs things by hand, Steward changes settings.
const LEVEL = { Viewer: 1, Grower: 2, Steward: 3 };
export function gate(role, online, need) {
  if (need !== 'Signed' && !online) return { ok: false, why: 'The controller is out of reach. Changes wait until it answers again.' };
  if (!role) {
    return { ok: false, why: need === 'Steward' ? 'Sign in as a Steward to change this.'
      : need === 'Grower' ? 'Sign in as a Grower or Steward to do this.' : 'Sign in to see this.' };
  }
  if (need === 'Signed') return { ok: true, why: '' };
  if (LEVEL[role] >= LEVEL[need]) return { ok: true, why: '' };
  return { ok: false, why: need === 'Steward'
    ? `Only a Steward can change this. You are signed in as a ${role}.`
    : 'Viewers can look but not run things. Ask a Grower or Steward.' };
}
export function useGate(need) {
  const u = useUnit();
  return gate(u.role, u.online, need);
}

// ---- theme -----------------------------------------------------------------
const THEME_KEY = 'pg-theme';
const osTheme = () => (typeof matchMedia !== 'undefined' && matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark');
function readStored() { try { return localStorage.getItem(THEME_KEY); } catch { return null; } }
export function initialTheme() {
  const s = readStored();
  return s === 'light' || s === 'dark' ? s : osTheme();
}
export function useTheme() {
  const [theme, setTheme] = React.useState(initialTheme);
  React.useEffect(() => {
    document.documentElement.dataset.theme = theme;
    const meta = document.querySelector('meta[name=theme-color]');
    if (meta) meta.setAttribute('content', theme === 'dark' ? '#22362F' : '#ECE3CE');
  }, [theme]);
  // Follow the OS until the person picks one.
  React.useEffect(() => {
    if (typeof matchMedia === 'undefined') return undefined;
    const mq = matchMedia('(prefers-color-scheme: light)');
    const on = () => { if (!readStored()) setTheme(mq.matches ? 'light' : 'dark'); };
    mq.addEventListener ? mq.addEventListener('change', on) : mq.addListener(on);
    return () => (mq.removeEventListener ? mq.removeEventListener('change', on) : mq.removeListener(on));
  }, []);
  const toggle = () => setTheme((t) => {
    const n = t === 'dark' ? 'light' : 'dark';
    try { localStorage.setItem(THEME_KEY, n); } catch { /* private mode: this visit only */ }
    return n;
  });
  return [theme, toggle];
}

// ---- controls ----------------------------------------------------------------
export function Switch({ checked, onChange, label, disabled, color, title }) {
  return (
    <button type="button" className="rock" role="switch" aria-checked={!!checked} aria-label={label}
      title={title} disabled={disabled} style={color ? { '--c': color } : undefined}
      onClick={() => onChange && onChange(!checked)} />
  );
}

// A number with − and +. Typing is free until blur, then it clamps.
export function Num({ value, onChange, min = 0, max = 9999, step = 1, unit, label, disabled, invalid, allowBlank }) {
  const [txt, setTxt] = React.useState(value == null ? '' : String(value));
  React.useEffect(() => { setTxt(value == null ? '' : String(value)); }, [value]);
  const clamp = (n) => Math.max(min, Math.min(max, n));
  const commit = (raw) => {
    if (raw === '' && allowBlank) { onChange(null); return; }
    const n = step < 1 ? parseFloat(raw) : parseInt(raw, 10);
    if (isNaN(n)) { setTxt(value == null ? '' : String(value)); return; }
    const v = clamp(Math.round(n / step) * step);
    setTxt(String(v));
    if (v !== value) onChange(v);
  };
  const bump = (d) => onChange(clamp(Math.round(((Number(value) || 0) + d) / step) * step));
  return (
    <span className={'num' + (invalid ? ' bad' : '')}>
      <button type="button" disabled={disabled || (value != null && value <= min)} onClick={() => bump(-step)} aria-label={`Less ${label || ''}`.trim()}>−</button>
      <input inputMode={step < 1 ? 'decimal' : 'numeric'} value={txt} disabled={disabled} aria-label={label} aria-invalid={invalid || undefined}
        onChange={(e) => setTxt(e.target.value)} onBlur={(e) => commit(e.target.value.trim())}
        onKeyDown={(e) => { if (e.key === 'Enter') commit(e.currentTarget.value.trim()); }} />
      {unit && <em>{unit}</em>}
      <button type="button" disabled={disabled || (value != null && value >= max)} onClick={() => bump(step)} aria-label={`More ${label || ''}`.trim()}>+</button>
    </span>
  );
}

export function Seg({ value, options, onChange, label, disabled }) {
  return (
    <span className="seg" role="group" aria-label={label}>
      {options.map(([v, text]) => (
        <button type="button" key={String(v)} aria-pressed={value === v} disabled={disabled}
          onClick={() => onChange(v)}>{text}</button>
      ))}
    </span>
  );
}

// ---- dialogs ------------------------------------------------------------------
const FOCUSABLE = 'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';
export function Modal({ title, children, onClose, wide, initialFocus, role = 'dialog', closeOnScrim = true }) {
  const ref = React.useRef(null);
  const id = React.useId();
  React.useEffect(() => {
    const prev = document.activeElement;
    const el = ref.current;
    const first = (initialFocus && el.querySelector(initialFocus)) || el.querySelector('[data-autofocus]') || el.querySelector(FOCUSABLE) || el;
    first.focus();
    const onKey = (e) => {
      if (e.key === 'Escape') { e.stopPropagation(); onClose && onClose(); return; }
      if (e.key !== 'Tab') return;
      const items = [...el.querySelectorAll(FOCUSABLE)].filter((x) => x.offsetParent !== null || x === document.activeElement);
      if (!items.length) { e.preventDefault(); return; }
      const a = items[0], z = items[items.length - 1];
      if (e.shiftKey && document.activeElement === a) { e.preventDefault(); z.focus(); }
      else if (!e.shiftKey && document.activeElement === z) { e.preventDefault(); a.focus(); }
    };
    el.addEventListener('keydown', onKey);
    return () => { el.removeEventListener('keydown', onKey); if (prev && prev.focus) prev.focus(); };
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className="scrim" onMouseDown={(e) => { if (closeOnScrim && e.target === e.currentTarget && onClose) onClose(); }}>
      <div ref={ref} className={'modal' + (wide ? ' wide' : '')} role={role} aria-modal="true" aria-labelledby={id} tabIndex={-1}>
        <h4 id={id}>{title}</h4>
        {children}
      </div>
    </div>
  );
}

export function Confirm({ title = 'Are you sure?', body, confirmLabel = 'Yes, do it', danger, onConfirm, onCancel }) {
  const [busy, setBusy] = React.useState(false);
  const go = async () => {
    if (busy) return;
    setBusy(true);
    try { await onConfirm(); } finally { setBusy(false); }
  };
  return (
    <Modal title={title} onClose={onCancel} role="alertdialog" initialFocus=".btn[data-cancel]">
      <p>{body}</p>
      <div className="btn-row">
        <button type="button" className="btn" data-cancel onClick={onCancel}>Cancel</button>
        <button type="button" className={'btn ' + (danger ? 'danger' : 'primary')} disabled={busy} onClick={go}>{busy ? 'Working…' : confirmLabel}</button>
      </div>
    </Modal>
  );
}

// One confirm at a time for a whole screen: ask({ title, body, ... }).
export function useConfirm() {
  const [c, setC] = React.useState(null);
  const ask = React.useCallback((opts) => setC(opts), []);
  const node = c ? (
    <Confirm {...c} onCancel={() => setC(null)} onConfirm={async () => { await c.onConfirm(); setC(null); }} />
  ) : null;
  return [ask, node];
}

// ---- layout pieces ----------------------------------------------------------------
export function Lock({ why, children }) {
  if (!why) return null;
  return <div className="lock" role="note"><span>{why}</span>{children}</div>;
}

export function Sec({ id, title, tag, children, intro }) {
  return (
    <section className="sec" id={id} aria-labelledby={id + '-h'}>
      <header><h3 id={id + '-h'}>{title}</h3>{tag && <span className="tag">{tag}</span>}</header>
      {intro && <p className="intro">{intro}</p>}
      {children}
    </section>
  );
}

export function F({ label, hint, isNew, children, stack, first, htmlFor }) {
  return (
    <div className={'f' + (stack ? ' stack' : '') + (first ? ' first' : '')}>
      <div className="l">
        <b>{htmlFor ? <label htmlFor={htmlFor}>{label}</label> : label}{isNew && <span className="new">new</span>}</b>
        {hint && <span>{hint}</span>}
      </div>
      {children != null && <div className="ctl">{children}</div>}
    </div>
  );
}

export const New = () => <span className="new">new</span>;

// ---- formatting -------------------------------------------------------------------
const pad = (n) => String(n).padStart(2, '0');
// "13:00" -> "1:00 PM" in the viewer's own style.
export function hm12(v) {
  if (!/^\d\d:\d\d$/.test(v || '')) return '';
  const [h, m] = v.split(':').map(Number);
  const d = new Date(2000, 0, 1, h, m);
  return d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
}
export const clockOf = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }); };
export const dayClock = (iso) => {
  const d = new Date(iso); if (isNaN(d)) return '';
  const same = d.toDateString() === new Date().toDateString();
  return (same ? '' : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ' ') + clockOf(iso);
};
export function ago(iso) {
  const d = new Date(iso); if (isNaN(d)) return '';
  const m = Math.max(0, Math.round((Date.now() - d.getTime()) / 60000));
  if (m < 1) return 'just now';
  if (m < 90) return m + ' min ago';
  if (m < 48 * 60) return Math.round(m / 60) + ' h ago';
  return Math.round(m / 1440) + ' days ago';
}
export const hhmmToH = (v) => { if (!/^\d\d:\d\d$/.test(v || '')) return null; const [h, m] = v.split(':').map(Number); return h + m / 60; };
export const shelfLabel = (n) => 'Shelf ' + pad(Number(n));
