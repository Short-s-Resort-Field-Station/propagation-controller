// A tab served by an add-on (docs/ADDONS.md §5). The add-on serves an ES
// module that bundles its own React and CSS; this component loads it with a
// dynamic import, mounts it into a bare element and hands it `ctx`:
//   base       the API base ("/propagate/api/v1")
//   session    null, or { username, role } with the stored role code
//   theme      "dark" or "light"
//   navigate   (hash) => void, switches pages
//   toast      (message, kind) => void, the page's own message line
// It calls update(ctx) when the session or theme changes and unmount() when
// the tab closes. A tab that is down or fails to load says so in its place.
// The shelf cameras are such an add-on: their screens live in the private
// add-on, never in this package.
import React from 'react';
import { BASE } from '../live/api.js';

// The module URL for a tab path from /addons ("/api/v1/vision/ui/tab.js").
export const addonModuleUrl = (tab) => BASE.replace(/\/api\/v1$/, '') + tab;

// The browser's own module loader. Vite must leave the URL alone: the module
// is the add-on's, not part of this build.
const browserImport = (url) => import(/* @vite-ignore */ url);

// The handle mount returns ({update, unmount}); a module may export update
// and unmount itself instead.
function handleOf(mod, returned) {
  const h = returned || {};
  return {
    update: typeof h.update === 'function' ? h.update.bind(h) : mod.update,
    unmount: typeof h.unmount === 'function' ? h.unmount.bind(h) : mod.unmount,
  };
}

export function AddonTab({ addon, url, ctx, importer = browserImport }) {
  const el = React.useRef(null);
  const handle = React.useRef(null);
  const ctxRef = React.useRef(ctx);
  ctxRef.current = ctx;
  const [state, setState] = React.useState('loading'); // loading | mounted | failed

  React.useEffect(() => {
    if (!addon.up) return undefined;
    let cancelled = false;
    setState('loading');
    importer(url).then((mod) => {
      if (cancelled) return;
      if (!mod || typeof mod.mount !== 'function') throw new Error('the module has no mount()');
      handle.current = handleOf(mod, mod.mount(el.current, ctxRef.current));
      setState('mounted');
    }).catch((e) => {
      if (cancelled) return;
      // eslint-disable-next-line no-console
      console.error(`add-on ${addon.name}:`, e);
      setState('failed');
    });
    return () => {
      cancelled = true;
      const h = handle.current;
      handle.current = null;
      if (h && typeof h.unmount === 'function') {
        try { h.unmount(); } catch (e) { console.error(`add-on ${addon.name} unmount:`, e); } // eslint-disable-line no-console
      }
    };
  }, [addon.name, addon.up, url, importer]);

  // The session or the theme changed: tell the mounted tab.
  const sessionKey = ctx.session ? ctx.session.username + '/' + ctx.session.role : '';
  React.useEffect(() => {
    const h = handle.current;
    if (state !== 'mounted' || !h || typeof h.update !== 'function') return;
    try { h.update(ctxRef.current); } catch (e) { console.error(`add-on ${addon.name} update:`, e); } // eslint-disable-line no-console
  }, [sessionKey, ctx.theme, state, addon.name]);

  if (!addon.up) {
    return <div className="addon-tab"><p className="note">{addon.title || addon.name} is not running.</p></div>;
  }
  return (
    <div className="addon-tab">
      {state === 'failed' && <p className="note">{addon.title || addon.name} could not be loaded.</p>}
      {/* The add-on owns everything inside this element. */}
      <div ref={el} hidden={state === 'failed'} />
    </div>
  );
}
