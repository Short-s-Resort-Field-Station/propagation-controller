// Every svc.* call and actions.* call a v2 screen makes exists on the live
// unit: makeSvc (v2/live.js) and useUnitState's actions. A call renamed on
// one side only would otherwise pass every other test and fail on the rack.
import { describe, it, expect } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import { renderHook } from '@testing-library/react';
import { makeSvc } from './live.js';
import { useUnitState } from '../live/useUnitState.js';
import { demoUnit } from './demo.js';

const DIR = __dirname;
const source = fs.readdirSync(DIR)
  .filter((f) => /\.(js|jsx)$/.test(f) && !/\.test\./.test(f) && f !== 'demo.js')
  .map((f) => fs.readFileSync(path.join(DIR, f), 'utf8')).join('\n');
const used = (re) => [...new Set([...source.matchAll(re)].map((m) => m.slice(1).filter(Boolean).join('.')))].sort();
const has = (obj, dotted) => dotted.split('.').reduce((o, k) => (o == null ? undefined : o[k]), obj) !== undefined;

describe('v2 screens ↔ the live unit', () => {
  const svcCalls = used(/svc\.([a-zA-Z]+)(?:\.([a-zA-Z]+))?/g);
  const actionCalls = used(/actions\.([a-zA-Z]+)/g);

  it('finds the calls it checks', () => {
    expect(svcCalls.length).toBeGreaterThan(20);
    expect(actionCalls).toContain('assign');
  });

  it('every svc call exists on makeSvc and on the demo svc', () => {
    const live = makeSvc();
    const demo = demoUnit().svc;
    expect(svcCalls.filter((n) => !has(live, n)), 'missing on makeSvc').toEqual([]);
    expect(svcCalls.filter((n) => !has(demo, n)), 'missing on the demo svc').toEqual([]);
  });

  it('every action exists on useUnitState', () => {
    globalThis.fetch = () => new Promise(() => {});
    const { result, unmount } = renderHook(() => useUnitState('manual_web'));
    const [, actions] = result.current;
    expect(actionCalls.filter((n) => typeof actions[n] !== 'function')).toEqual([]);
    unmount();
    delete globalThis.fetch;
  });
});
