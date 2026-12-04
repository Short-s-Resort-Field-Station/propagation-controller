// The calls the v2 control center added (2026-12-04): each goes to the
// right method and path, and a 204 delete resolves without a body.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { api, BASE } from './api.js';

let calls;
function stub(status = 200, body = {}) {
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (url, opts = {}) => {
    calls.push({ url: String(url).replace(BASE, ''), method: opts.method || 'GET', body: opts.body ? JSON.parse(opts.body) : null });
    return { ok: status < 300, status, statusText: 'x', json: async () => { if (status === 204) throw new Error('no body'); return body; } };
  }));
}
afterEach(() => vi.unstubAllGlobals());

describe('api v2 additions', () => {
  it('deleteBatch sends DELETE /batches/{id} and accepts a 204', async () => {
    stub(204);
    await expect(api.deleteBatch(12)).resolves.toBe(true);
    expect(calls).toEqual([{ url: '/batches/12', method: 'DELETE', body: null }]);
  });
  it('deleteBatch surfaces the server message on a refusal', async () => {
    stub(403, { error: 'your role (operator) cannot perform this action — admin required' });
    await expect(api.deleteBatch(3)).rejects.toThrow(/admin required/);
  });
  it('clearLockout posts the actor to the lockout key, escaped', async () => {
    stub(200, { status: 'ok' });
    await api.clearLockout('pump no/flow', 'manual_web');
    expect(calls[0]).toEqual({ url: '/safety/lockouts/pump%20no%2Fflow/clear', method: 'POST', body: { actor: 'manual_web' } });
  });
  it('deleteProfile and deleteUser use DELETE on their ids', async () => {
    stub(200, { status: 'deleted' });
    await api.deleteProfile(7);
    await api.deleteUser('maria r');
    expect(calls.map((c) => c.method + ' ' + c.url)).toEqual(['DELETE /species-profiles/7', 'DELETE /users/maria%20r']);
  });
});
