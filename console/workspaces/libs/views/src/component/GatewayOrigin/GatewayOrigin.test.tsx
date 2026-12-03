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

import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '../../../test-utils/render';
import { FromGatewayChip, GatewayManagedNotice } from '.';

describe('FromGatewayChip', () => {
  it('renders the From gateway label', () => {
    renderWithProviders(<FromGatewayChip />);
    expect(screen.getByText('From gateway')).toBeInTheDocument();
  });
});

describe('GatewayManagedNotice', () => {
  it('renders the message as an alert', () => {
    renderWithProviders(<GatewayManagedNotice message="Managed on the gateway." />);
    expect(screen.getByRole('alert')).toHaveTextContent('Managed on the gateway.');
  });
});
