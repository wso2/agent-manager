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

import type { Span } from '@agent-management-platform/types';
import { screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '../../../test-utils/render';
import { TraceExplorer } from './TraceExplorer';

const span = (spanId: string, name: string, extra: Partial<Span> = {}): Span => ({
  spanId,
  name,
  startTime: '2026-11-01T12:00:00Z',
  durationInNanos: 1_000_000,
  ...extra,
});

describe('TraceExplorer', () => {
  it('shows a Gateway chip on gateway spans only', () => {
    renderWithProviders(
      <TraceExplorer
        spans={[
          span('root', 'invoke_agent bot', { source: 'agent' }),
          span('gw', 'external_processing.process', { parentSpanId: 'root', source: 'gateway' }),
          span('llm', 'chat gpt-4o', { parentSpanId: 'root' }),
        ]}
        onOpenAttributesClick={vi.fn()}
        selectedSpan={null}
      />,
    );
    expect(screen.getAllByText('Gateway')).toHaveLength(1);
    const gatewayRow = screen.getByText('external_processing.process').closest('button');
    expect(gatewayRow).not.toBeNull();
    expect(within(gatewayRow as HTMLElement).getByText('Gateway')).toBeInTheDocument();
  });
});
