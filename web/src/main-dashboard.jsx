// The web control center, served at "/propagate/" (v2, 2026-12-04; design
// in docs/design-handoff/v2). The rack's touch face is main-rack.jsx.
import React from 'react';
import ReactDOM from 'react-dom/client';
import './v2/fonts.css';
import './v2/v2.css';
import { App } from './v2/App.jsx';
import { useLiveUnit } from './v2/live.js';
import { initialTheme } from './v2/ui.jsx';

function Root() {
  const { unit, loading } = useLiveUnit();
  if (loading) return <div className="loading" role="status">Connecting to Propagation Unit 01…</div>;
  return <App unit={unit} />;
}

// Set the theme before the first paint so the page never flashes the wrong one.
document.documentElement.dataset.theme = initialTheme();
ReactDOM.createRoot(document.getElementById('root')).render(<Root />);
