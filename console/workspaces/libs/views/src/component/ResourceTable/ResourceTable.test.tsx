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

import { fireEvent, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '../../../test-utils/render';
import { ResourceTable, resourceInitials } from './ResourceTable';

const renderTable = (onOpen = vi.fn()) =>
  renderWithProviders(
    <ResourceTable>
      <ResourceTable.Head>
        <ResourceTable.Row variant="table">
          <ResourceTable.Cell>Name</ResourceTable.Cell>
          <ResourceTable.Cell>Type</ResourceTable.Cell>
          <ResourceTable.Cell>Last Updated</ResourceTable.Cell>
        </ResourceTable.Row>
      </ResourceTable.Head>
      <ResourceTable.Body>
        <ResourceTable.Row clickable onClick={onOpen}>
          <ResourceTable.Cell>
            <ResourceTable.Name name="Untitled API" />
          </ResourceTable.Cell>
          <ResourceTable.Cell>
            <ResourceTable.Text>REST API</ResourceTable.Text>
          </ResourceTable.Cell>
          <ResourceTable.Cell>
            <ResourceTable.Time>4 seconds ago</ResourceTable.Time>
          </ResourceTable.Cell>
        </ResourceTable.Row>
      </ResourceTable.Body>
    </ResourceTable>,
  );

describe('ResourceTable', () => {
  it('renders the column titles and a row with its name, text and time', () => {
    renderTable();
    expect(screen.getByRole('columnheader', { name: 'Name' })).toBeInTheDocument();
    const row = screen.getAllByRole('row')[1];
    expect(within(row).getByText('Untitled API')).toBeInTheDocument();
    expect(within(row).getByText('UN')).toBeInTheDocument();
    expect(within(row).getByText('REST API')).toBeInTheDocument();
    expect(within(row).getByText('4 seconds ago')).toBeInTheDocument();
  });

  it('opens a clickable row', () => {
    const onOpen = vi.fn();
    renderTable(onOpen);
    fireEvent.click(screen.getByText('Untitled API'));
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it('uses the given avatar instead of the initials', () => {
    renderWithProviders(<ResourceTable.Name name="OpenAI" avatar={<img alt="logo" />} />);
    expect(screen.getByRole('img', { name: 'logo' })).toBeInTheDocument();
    expect(screen.queryByText('OP')).not.toBeInTheDocument();
  });

  it('shows the end adornment after the name', () => {
    renderWithProviders(
      <ResourceTable.Name name="OpenAI" endAdornment={<span>Discovered</span>} />,
    );
    expect(screen.getByText('OpenAI')).toBeInTheDocument();
    expect(screen.getByText('Discovered')).toBeInTheDocument();
  });
});

describe('resourceInitials', () => {
  it('takes the first two letters', () => {
    expect(resourceInitials('Untitled API')).toBe('UN');
    expect(resourceInitials('Support Agent')).toBe('SU');
    expect(resourceInitials('x')).toBe('X');
    expect(resourceInitials('  ')).toBe('?');
  });
});
