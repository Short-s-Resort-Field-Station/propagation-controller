// Behaviour, wording and frame shared by the two rack faces (plates-face.jsx
// and list-face.jsx), so a wording or safety change is made once. Lockout
// wording shared with the dashboard is in vocabulary.js.
import React from 'react';

// The engraved frame every rack screen sits in: grain, two rules and four
// corner marks.
export function RackFrame() {
  return (
    <React.Fragment>
      <div className="rack-grain"></div>
      <div className="rack-frame"></div><div className="rack-frame inner"></div>
      <span className="rack-corner tl"></span><span className="rack-corner tr"></span>
      <span className="rack-corner bl"></span><span className="rack-corner br"></span>
    </React.Fragment>
  );
}

// The theme button's glyph: a moon on the light face, a sun on the dark one.
export function ThemeIcon({ theme, size }) {
  return theme === 'light'
    ? <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><path d="M20 13.5A8 8 0 1 1 10.5 4 6.5 6.5 0 0 0 20 13.5Z"/></svg>
    : <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="12" cy="12" r="4.4"/><path d="M12 2.5v2.6M12 18.9v2.6M2.5 12h2.6M18.9 12h2.6M5 5l1.8 1.8M17.2 17.2 19 19M19 5l-1.8 1.8M6.8 17.2 5 19"/></svg>;
}

// The mode a scheduled relay is in: its manual override, or 'auto'.
export const relayMode = (override) => (override ? override.mode : 'auto');

// On / Off / Auto for the lights or the fans, lit by mode. Each face passes
// its own element and class so the switch keeps its look.
const MODES = [['on', 'On'], ['off', 'Off'], ['auto', 'Auto']];
export function ModeSwitch({ mode, disabled, onSet, as: Tag = 'div', className }) {
  return (
    <Tag className={className}>
      {MODES.map(([m, label]) => (
        <button key={m} className={mode === m ? 'on' : ''} disabled={disabled} onClick={() => onSet(m)}>{label}</button>
      ))}
    </Tag>
  );
}

// The engine's cycle phase, in the panel's own words.
const CYCLE_LABEL = {
  precheck: 'Prechecks', opening_valve: 'Opening valve', starting_pump: 'Starting pump',
  flooding: 'Pump active · valve open', stopping_pump: 'Stopping pump',
  draining: 'Draining · valve open · pump off', closing_valve: 'Closing valve',
};
export function cycleText(cycle, fallback) {
  if (!cycle) return fallback;
  const txt = CYCLE_LABEL[cycle.state] || cycle.state || fallback;
  return cycle.duration ? `${txt} · ${cycle.duration} s` : txt;
}

// Seconds as the panel says them: "45 s" up to two minutes, then minutes.
export const fmtSecs = (sec) => (sec >= 120 ? `${Math.round(sec / 60)} min` : `${sec} s`);

// Press and hold for `ms` to fire. Returns the pointer handlers to spread on
// the element. Used for the hidden power-down and service popups.
export function usePressHold(ms, onFire) {
  const timer = React.useRef(null);
  const fireRef = React.useRef(onFire);
  fireRef.current = onFire;
  React.useEffect(() => () => clearTimeout(timer.current), []);
  const start = () => {
    if (timer.current) return;
    timer.current = setTimeout(() => { timer.current = null; fireRef.current(); }, ms);
  };
  const end = () => { if (timer.current) { clearTimeout(timer.current); timer.current = null; } };
  return { onPointerDown: start, onPointerUp: end, onPointerLeave: end, onPointerCancel: end, onContextMenu: (e) => e.preventDefault() };
}

// The hidden power-down: hold the title 3 s for the popup. Nothing visible,
// nothing to bump by accident. state: 'idle' | 'ask' | 'down'.
export function usePowerDown(onShutdown) {
  const [state, setState] = React.useState('idle');
  const hold = usePressHold(3000, () => setState('ask'));
  const confirm = async () => {
    setState('down');
    const ok = await onShutdown();
    if (ok === false) setState('idle');
  };
  return { state, hold, cancel: () => setState('idle'), confirm };
}

// One irrigation command in flight at a time: the button that fired stays
// inert until its promise settles. `fire(fn, arg, onOk)` runs onOk when the
// action resolves true (useUnitState actions never reject).
export function useOneAtATime() {
  const [pending, setPending] = React.useState(false);
  const pendingRef = React.useRef(false);
  const fire = (fn, arg, onOk) => {
    if (pendingRef.current || !arg) return;
    pendingRef.current = true; setPending(true);
    Promise.resolve(fn(arg))
      .then((ok) => { if (ok && onOk) onOk(); })
      .finally(() => { pendingRef.current = false; setPending(false); });
  };
  return [pending, fire];
}

const CONFIRM_BACK = { position: 'absolute', inset: 0, zIndex: 30, background: 'rgba(11,9,7,0.8)', backdropFilter: 'blur(2px)', display: 'flex', alignItems: 'center', justifyContent: 'center' };

// A popup over the rack face. `back` picks the backdrop: 'power' (the
// rack-power class) or 'confirm' (the dimmed confirm overlay). `tone` is the
// border and title colour.
export function RackPopup({ back = 'power', tone, maxWidth, padding = '22px 26px', color = 'var(--lcd)', title, actions, onClose, children }) {
  const backProps = back === 'confirm'
    ? { className: 'rack-confirm-back', style: CONFIRM_BACK }
    : { className: 'rack-power' };
  return (
    <div {...backProps} onClick={onClose}>
      <div onClick={(e) => e.stopPropagation()}
        style={{ background: '#1B1812', border: '1.5px solid ' + tone, borderRadius: 10, padding, maxWidth, textAlign: 'center', color }}>
        <div style={{ fontFamily: '"Zilla Slab",serif', fontWeight: 900, fontSize: 18, marginBottom: 8, color: tone }}>{title}</div>
        <div style={{ fontFamily: '"Newsreader",serif', fontSize: 15, lineHeight: 1.5, ...(actions ? { marginBottom: 18 } : null) }}>{children}</div>
        {actions}
      </div>
    </div>
  );
}

// The power-down popup for either face; each face passes its own button
// classes so the buttons keep its look.
export function PowerDownPopup({ power, color, cancelButton, confirmButton }) {
  if (power.state === 'idle') return null;
  const asking = power.state === 'ask';
  return (
    <RackPopup tone="var(--ochre-l)" maxWidth={440} color={color}
      onClose={() => { if (asking) power.cancel(); }}
      title={asking ? 'Power down Unit 01?' : 'Shutting down'}
      actions={asking ? (
        <div style={{ display: 'flex', gap: 10, justifyContent: 'center' }}>
          <button {...cancelButton} onClick={power.cancel}>Cancel</button>
          <button {...confirmButton} onClick={power.confirm}>Shut Down</button>
        </div>
      ) : null}>
      {asking
        ? 'Stops any watering, switches every relay off, and shuts the controller down cleanly. Switch the power off once the screen goes dark.'
        : 'Relays off. The screen will go dark in a few seconds.'}
    </RackPopup>
  );
}
