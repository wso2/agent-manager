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
import { McpServerAnimation } from './McpServerAnimation';

const setReducedMotion = (reduce: boolean) => {
  window.matchMedia = vi.fn().mockReturnValue({ matches: reduce }) as never;
};

describe('McpServerAnimation', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('connects, discovers the tools one by one, then shows who uses the server', () => {
    setReducedMotion(false);
    render(<McpServerAnimation />);
    const root = screen.getByTestId('mcp-server-animation');
    expect(root).toHaveAttribute('aria-hidden', 'true');
    expect(root).toHaveTextContent('Connecting');
    expect(root).toHaveTextContent('0 / 4');

    act(() => vi.advanceTimersByTime(1900));
    expect(root).toHaveTextContent('Connected');
    expect(root).toHaveTextContent('2 / 4');

    act(() => vi.advanceTimersByTime(2000));
    expect(root).toHaveTextContent('4 / 4');
    expect(root).toHaveTextContent('3 agents');
  });

  it('rests on the finished card with reduced motion', () => {
    setReducedMotion(true);
    render(<McpServerAnimation />);
    expect(screen.getByTestId('mcp-server-animation')).toHaveTextContent(
      '4 / 4'
    );
  });
});
