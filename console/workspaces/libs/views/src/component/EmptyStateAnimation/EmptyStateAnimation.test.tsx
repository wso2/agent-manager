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

import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { EmptyStateAnimation } from './EmptyStateAnimation';

const setReducedMotion = (reduce: boolean) => {
  window.matchMedia = vi.fn().mockReturnValue({ matches: reduce }) as never;
};

describe('EmptyStateAnimation', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('types the demo name in, then shows the ready card', () => {
    setReducedMotion(false);
    render(<EmptyStateAnimation kind="agent" />);
    const root = screen.getByTestId('empty-state-animation');
    expect(root).toHaveAttribute('aria-hidden', 'true');
    expect(root).not.toHaveTextContent('support-agent');

    act(() => vi.advanceTimersByTime(3500));
    expect(root).toHaveTextContent('support-agent');
    expect(root).toHaveTextContent('Externally hosted');
    expect(root).toHaveTextContent('Ready');
  });

  it('rests on the finished card with reduced motion', () => {
    setReducedMotion(true);
    render(<EmptyStateAnimation kind="agent" />);
    expect(screen.getByTestId('empty-state-animation')).toHaveTextContent('support-agent');
  });
});
