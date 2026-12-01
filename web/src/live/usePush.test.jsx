// A switch flips at once and flips back if the controller refuses it.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act, waitFor } from '@testing-library/react';
import { api } from './api.js';
import { usePush } from './usePush.js';

const sub = { endpoint: 'https://push.example/1' };

beforeEach(() => {
  vi.stubGlobal('Notification', { permission: 'granted' });
  vi.stubGlobal('PushManager', function PushManager() {});
  Object.defineProperty(navigator, 'serviceWorker', { configurable: true,
    value: { ready: Promise.resolve({ pushManager: { getSubscription: async () => sub } }) } });
  vi.spyOn(api, 'pushLookup').mockResolvedValue({ subscription: { prefs: { dry: true, watering: false } } });
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); delete navigator.serviceWorker; });

describe('usePush.setPref', () => {
  it('keeps the new value when the controller takes it', async () => {
    vi.spyOn(api, 'pushUpsert').mockResolvedValue({ subscription: { prefs: { dry: true, watering: true } } });
    const { result } = renderHook(() => usePush({ name: 'g' }));
    await waitFor(() => expect(result.current.enabled).toBe(true));
    await act(() => result.current.setPref('watering', true));
    expect(result.current.prefs).toEqual({ dry: true, watering: true });
    expect(result.current.error).toBeNull();
  });

  it('rolls back and says why when the controller refuses', async () => {
    vi.spyOn(api, 'pushUpsert').mockRejectedValue(new Error('no reply'));
    const { result } = renderHook(() => usePush({ name: 'g' }));
    await waitFor(() => expect(result.current.enabled).toBe(true));
    await act(() => result.current.setPref('dry', false));
    expect(result.current.prefs).toEqual({ dry: true, watering: false });
    expect(result.current.error).toBe('no reply');
  });
});
