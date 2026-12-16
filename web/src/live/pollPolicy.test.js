import { describe, it, expect } from 'vitest';
import { isLocalHost, pollPolicy, pollWait, pushWait } from './pollPolicy.js';

describe('isLocalHost', () => {
  it('knows the unit and the local network', () => {
    for (const h of ['localhost', '127.0.0.1', '192.168.1.123', '10.0.0.4', '172.20.1.1', 'piconium', 'piconium.local', '[::1]', '']) {
      expect(isLocalHost(h), h).toBe(true);
    }
  });
  it('treats public names and addresses as remote', () => {
    for (const h of ['shortsfieldstation.org', 'www.shortsfieldstation.org', 'unit01.shortsfieldstation.org', '8.8.8.8', '172.32.0.1', '192.169.1.1']) {
      expect(isLocalHost(h), h).toBe(false);
    }
  });
});

describe('poll policy', () => {
  const local = pollPolicy('192.168.1.123');
  const remote = pollPolicy('shortsfieldstation.org');

  it('polls the public address far less often', () => {
    expect(local.fast).toBe(2500);
    expect(local.slow).toBe(15000);
    expect(remote.fast).toBeGreaterThanOrEqual(15000);
    expect(remote.slow).toBeGreaterThanOrEqual(60000);
  });
  it('never polls a hidden page', () => {
    expect(pollWait({ policy: local, sseUp: false, hidden: true, sinceLast: 1e9 })).toBe(Infinity);
    expect(pollWait({ policy: remote, sseUp: true, hidden: true, sinceLast: 1e9 })).toBe(Infinity);
  });
  it('polls when the interval has passed', () => {
    expect(pollWait({ policy: local, sseUp: false, hidden: false, sinceLast: 2500 })).toBe(0);
    expect(pollWait({ policy: local, sseUp: true, hidden: false, sinceLast: 2500 })).toBe(12500);
    expect(pollWait({ policy: remote, sseUp: false, hidden: false, sinceLast: 2500 })).toBe(12500);
  });
  it('ignores pushes while hidden and spaces them out when remote', () => {
    expect(pushWait({ policy: local, hidden: true, sinceLast: 0, debounce: 300 })).toBe(null);
    expect(pushWait({ policy: local, hidden: false, sinceLast: 0, debounce: 300 })).toBe(300);
    expect(pushWait({ policy: remote, hidden: false, sinceLast: 5000, debounce: 300 })).toBe(10000);
    expect(pushWait({ policy: remote, hidden: false, sinceLast: 60000, debounce: 300 })).toBe(300);
  });
});
