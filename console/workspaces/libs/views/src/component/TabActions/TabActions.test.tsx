/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { TabActions, TabActionsProvider } from './TabActions';

describe('TabActions', () => {
  it('renders in place outside a tabbed card', () => {
    render(
      <TabActions>
        <button type="button">Create</button>
      </TabActions>
    );
    expect(screen.getByRole('button', { name: 'Create' })).toBeTruthy();
  });

  it('renders nothing until the slot next to the tabs mounts', () => {
    render(
      <TabActionsProvider slot={null}>
        <TabActions>
          <button type="button">Create</button>
        </TabActions>
      </TabActionsProvider>
    );
    expect(screen.queryByRole('button', { name: 'Create' })).toBeNull();
  });

  it('renders into the slot next to the tabs', () => {
    const slot = document.createElement('div');
    document.body.appendChild(slot);
    render(
      <TabActionsProvider slot={slot}>
        <div data-testid="content">
          <TabActions>
            <button type="button">Create</button>
          </TabActions>
        </div>
      </TabActionsProvider>
    );
    expect(slot.contains(screen.getByRole('button', { name: 'Create' }))).toBe(true);
    expect(screen.getByTestId('content').childElementCount).toBe(0);
    slot.remove();
  });
});
