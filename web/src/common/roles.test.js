// Roles become permissions in one place.
import { describe, it, expect } from 'vitest';
import { toSession, accessFor } from './roles.js';

describe('toSession', () => {
  it('treats the rack console identity as the public', () => {
    expect(toSession({ username: 'rack', role: 'admin', implicit: true })).toBeNull();
    expect(toSession(null)).toBeNull();
  });
  it('maps each role to its name and permissions', () => {
    expect(toSession({ username: 'a', role: 'admin' })).toEqual({ name: 'a', role: 'Steward', code: 'admin', canOperate: true, canConfigure: true });
    expect(toSession({ username: 'o', role: 'operator' })).toEqual({ name: 'o', role: 'Grower', code: 'operator', canOperate: true, canConfigure: false });
    expect(toSession({ username: 'v', role: 'viewer' })).toEqual({ name: 'v', role: 'Viewer', code: 'viewer', canOperate: false, canConfigure: false });
  });
});

describe('accessFor', () => {
  it('gives the public nothing', () => {
    expect(accessFor(null)).toEqual({ signedIn: false, canOperate: false, canConfigure: false });
  });
  it('passes a session through', () => {
    expect(accessFor(toSession({ username: 'o', role: 'operator' }))).toEqual({ signedIn: true, canOperate: true, canConfigure: false });
  });
});
