// The rack instrument face, served at "/ui/touch". A fixed 880×528 logical
// canvas scaled to fill the physical panel (the Waveshare 5" is 800×480, the
// same 5:3 ratio, so it scales cleanly).
import React from 'react';
import ReactDOM from 'react-dom/client';
import './design/pgui.css';
import './design/rack/list-face.css';
import { PlatesFace } from './design/rack/plates-face.jsx';
import { ListFace } from './design/rack/list-face.jsx';
import { useUnitState } from './live/useUnitState.js';
import { fmtDay } from './common/time.js';

const CANVAS_W = 880, CANVAS_H = 528;

const fitScale = () => Math.min(
  window.innerWidth / CANVAS_W,
  window.innerHeight / CANVAS_H,
);

function useScale() {
  // Initial scale computed synchronously so the very first paint fits the
  // panel (kiosk boot shows no flash of unscaled UI).
  const [scale, setScale] = React.useState(fitScale);
  React.useEffect(() => {
    const fit = () => setScale(fitScale());
    window.addEventListener('resize', fit);
    return () => window.removeEventListener('resize', fit);
  }, []);
  return scale;
}

function App() {
  const [state, actions] = useUnitState('manual_touch');
  const scale = useScale();
  const [theme, setTheme] = React.useState(localStorage.getItem('rackTheme') || 'dark');
  const toggleTheme = () => {
    const next = theme === 'light' ? 'dark' : 'light';
    setTheme(next);
    localStorage.setItem('rackTheme', next);
  };
  // Deep links for kiosk shortcuts and testing:
  //   /ui/touch#shelf-1       open a shelf detail
  //   /ui/touch#theme-light   force a theme (also persists)
  //   /ui/touch#face-plates   the plates face (the default)
  //   /ui/touch#face-list     the parked list face (too small on the 5" panel)
  // Read once at load.
  const [links] = React.useState(() => {
    const hash = typeof location !== 'undefined' ? location.hash : '';
    const face = hash.match(/face-(plates|list)/);
    const shelf = hash.match(/shelf-(\d+)/);
    const theme = hash.match(/theme-(light|dark)/);
    return { face: face && face[1], shelf: shelf ? String(shelf[1]).padStart(2, '0') : null, theme: theme && theme[1] };
  });
  const face = links.face || localStorage.getItem('rackFace') || 'plates';
  React.useEffect(() => {
    if (links.face) localStorage.setItem('rackFace', links.face);
    if (links.theme) { setTheme(links.theme); localStorage.setItem('rackTheme', links.theme); }
  }, [links]);

  // Props both faces take. The list face has no safety reset (see
  // list-face.jsx), so the e-stop, latch and reset props go to the plates
  // face only.
  const faceProps = {
    shelves: state.shelves,
    reservoir: state.reservoir,
    reservoirOnline: state.reservoirOnline,
    rackStatus: state.rackStatus,
    lockouts: state.lockouts,
    rack: state.rack,
    lastSync: state.lastSync,
    toast: state.toast,
    onDismissToast: actions.dismissToast,
    clock: state.clock,
    day: fmtDay(),
    onWater: actions.water,
    onDrain: actions.drain,
    onPurge: actions.purge,
    onStop: actions.stop,
    onShutdown: actions.shutdown,
    onLight: actions.lights,
    onFan: actions.fans,
    theme,
    onThemeToggle: toggleTheme,
    initialOpen: links.shelf,
    connection: state.connection,
    maintenance: state.maintenance,
    onSetMaintenance: actions.setMaintenance,
    onSetEnabled: actions.setShelfEnabled,
  };

  if (!state.ready) {
    return (
      <div style={{ fontFamily: 'JetBrains Mono, monospace', color: '#A79F8B',
        background: '#14110C', height: '100vh', display: 'flex',
        alignItems: 'center', justifyContent: 'center', letterSpacing: '0.15em' }}>
        CONNECTING…
      </div>
    );
  }

  return (
    <div style={{
      width: '100vw', height: '100vh', overflow: 'hidden',
      background: '#14110C', display: 'flex',
      alignItems: 'center', justifyContent: 'center',
    }}>
      <div style={{
        width: CANVAS_W, height: CANVAS_H, flex: 'none',
        transform: `scale(${scale})`, transformOrigin: 'center center',
      }}>
        {face === 'plates' ? <PlatesFace {...faceProps} estop={state.estop} latched={state.latched} onSafetyReset={actions.safetyReset} reservoirCutoff={state.reservoirCutoff} /> : <ListFace {...faceProps} />}
      </div>
    </div>
  );
}

document.body.style.margin = '0';
ReactDOM.createRoot(document.getElementById('root')).render(<App />);
