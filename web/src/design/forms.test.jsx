// Form state: a reload never clobbers an edit.
import { describe, it, expect } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import { useForm } from './controls.jsx';

describe('useForm', () => {
  it('ignores a load while an edit is in progress, and takes it after a save', async () => {
    const { result } = renderHook(() => useForm({ on: '' }));
    act(() => result.current.load({ on: '06:00' }));
    expect(result.current.v.on).toBe('06:00');
    act(() => result.current.set('on', '07:00'));
    act(() => result.current.load({ on: '06:00' }));
    expect(result.current.v.on).toBe('07:00');
    await act(() => result.current.save(async () => {}));
    act(() => result.current.load({ on: '08:00' }));
    expect(result.current.v.on).toBe('08:00');
  });
});
