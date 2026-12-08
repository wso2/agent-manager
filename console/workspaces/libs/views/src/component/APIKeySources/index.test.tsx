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

import type { ReactNode } from 'react';
import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import {
  APIKeySourcesProvider,
  useAPIKeySources,
  useAPIKeySourcesPending,
  type APIKeySourceOption,
} from '.';

const source = { key: 'llm:keys', pluginId: 'llm', id: 'keys' } as unknown as APIKeySourceOption;

describe('API key sources', () => {
  it('are none, and settled, outside a plugin host', () => {
    const { result } = renderHook(() => ({
      sources: useAPIKeySources(),
      pending: useAPIKeySourcesPending(),
    }));
    expect(result.current).toEqual({ sources: [], pending: false });
  });

  it('are what the host provides', () => {
    const wrapper = ({ children }: { children: ReactNode }) => (
      <APIKeySourcesProvider value={{ sources: [source], isPending: true }}>
        {children}
      </APIKeySourcesProvider>
    );
    const { result } = renderHook(
      () => ({ sources: useAPIKeySources(), pending: useAPIKeySourcesPending() }),
      { wrapper }
    );
    expect(result.current).toEqual({ sources: [source], pending: true });
  });
});
