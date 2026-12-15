/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useLoopClock } from './useLoopClock';

const media = () => {
  const listeners = new Set<() => void>();
  const query = {
    matches: false,
    addEventListener: (_: string, fn: () => void) => listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => listeners.delete(fn),
  };
  window.matchMedia = vi.fn().mockReturnValue(query) as never;
  return {
    listeners,
    set(matches: boolean) {
      query.matches = matches;
      listeners.forEach((fn) => fn());
    },
  };
};

describe('useLoopClock', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('ticks and loops', () => {
    media();
    const { result } = renderHook(() => useLoopClock(5, 3));
    act(() => vi.advanceTimersByTime(300));
    expect(result.current).toEqual({ t: 3, loop: 0 });
    act(() => vi.advanceTimersByTime(200));
    expect(result.current).toEqual({ t: 0, loop: 1 });
  });

  it('stops on the rest frame when reduced motion turns on while mounted', () => {
    const m = media();
    const { result, unmount } = renderHook(() => useLoopClock(50, 40));
    act(() => vi.advanceTimersByTime(500));
    expect(result.current.t).toBe(5);

    act(() => m.set(true));
    expect(result.current).toEqual({ t: 40, loop: 0 });
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toEqual({ t: 40, loop: 0 });

    unmount();
    expect(m.listeners.size).toBe(0);
  });
});
