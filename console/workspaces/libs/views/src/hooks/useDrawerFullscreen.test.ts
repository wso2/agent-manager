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
import { describe, expect, it } from 'vitest';
import { useDrawerFullscreen } from './useDrawerFullscreen';

describe('useDrawerFullscreen', () => {
  it('starts windowed, toggles both ways and resets to windowed', () => {
    const { result } = renderHook(() => useDrawerFullscreen());
    expect(result.current.isFullscreen).toBe(false);

    act(() => result.current.toggle());
    expect(result.current.isFullscreen).toBe(true);

    act(() => result.current.toggle());
    expect(result.current.isFullscreen).toBe(false);

    act(() => result.current.toggle());
    act(() => result.current.reset());
    expect(result.current.isFullscreen).toBe(false);
  });
});
