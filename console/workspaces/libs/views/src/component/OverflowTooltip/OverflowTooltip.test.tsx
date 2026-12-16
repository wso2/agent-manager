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

import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { OverflowTooltip } from './OverflowTooltip';

function renderWithWidths(scrollWidth: number, clientWidth: number) {
  render(
    <OverflowTooltip title="A very long resource name">
      <span>A very long…</span>
    </OverflowTooltip>,
  );
  const el = screen.getByText('A very long…');
  Object.defineProperty(el, 'scrollWidth', { value: scrollWidth, configurable: true });
  Object.defineProperty(el, 'clientWidth', { value: clientWidth, configurable: true });
  fireEvent.mouseEnter(el);
  fireEvent.mouseOver(el);
  return el;
}

describe('OverflowTooltip', () => {
  it('shows the full text when the child is cut off', async () => {
    renderWithWidths(300, 120);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('A very long resource name');
  });

  it('stays quiet when the text fits', () => {
    renderWithWidths(100, 120);
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });
});
