/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from '@storybook/test';
import type { TraceFilters, TraceOverview } from '@agent-management-platform/types';
// Direct file imports: the subComponents index pulls in api-client via TraceDetails.
import { TraceFilterBar } from './subComponents/TraceFilterBar';
import { TracesView } from './subComponents/TracesView';
import { DEFAULT_TRACE_TIME, type TraceTime } from './traceTime';

const sampleTraces = [
  {
    traceId: 'trace-1',
    rootSpanName: 'invoke_agent',
    input: 'What is the weather in Colombo?',
    output: 'Error: upstream timeout',
    startTime: '2026-10-01T10:42:00Z',
    durationInNanos: 7_200_000_000,
    spanCount: 24,
    status: { errorCount: 2 },
    tokenUsage: { inputTokens: 3100, outputTokens: 1020, totalTokens: 4120 },
    conversationId: 'conv-7f3a9c2e-41d8-4b6f-9a0e-5c2d1e8b7f60',
  },
  {
    traceId: 'trace-2',
    rootSpanName: 'invoke_agent',
    input: 'Search the web for agent tracing',
    output: 'Error: tool call failed',
    startTime: '2026-10-01T10:31:00Z',
    durationInNanos: 5_800_000_000,
    spanCount: 21,
    status: { errorCount: 1 },
    tokenUsage: { inputTokens: 2100, outputTokens: 800, totalTokens: 2900 },
    conversationId: 'conv-7f3a9c2e-41d8-4b6f-9a0e-5c2d1e8b7f60',
  },
] as TraceOverview[];

interface FilteredTracesProps {
  initialFilters: TraceFilters;
  initialTime?: TraceTime;
  // Opens the Filters drawer on the initial filters.
  initialOpen?: boolean;
  traces: TraceOverview[];
  hasMore?: boolean;
  isLoadingMore?: boolean;
  loadError?: Error | null;
}

// The filter bar over the list, with filters and time held in local state instead of the URL.
function FilteredTraces({
  initialFilters,
  initialTime = DEFAULT_TRACE_TIME,
  initialOpen = false,
  traces,
  hasMore,
  isLoadingMore,
  loadError,
}: FilteredTracesProps) {
  const [filters, setFilters] = useState(initialFilters);
  const [time, setTime] = useState(initialTime);
  const [open, setOpen] = useState(initialOpen);
  return (
    <TraceFilterBar
      filters={filters}
      time={time}
      onChange={(nextFilters, nextTime) => {
        setFilters(nextFilters);
        setTime(nextTime);
      }}
      open={open}
      onOpenChange={setOpen}
      onTraceSearch={() => undefined}
    >
      <TracesView
        traces={traces}
        selectedTrace={null}
        hasMore={hasMore}
        isLoadingMore={isLoadingMore}
        loadError={loadError}
        hasActiveFilters={Object.keys(filters).length > 0}
        onTraceSelect={() => setOpen(false)}
        onLoadMore={async () => undefined}
        onConversationSelect={(conversationId) => setFilters({ ...filters, conversationId })}
      />
    </TraceFilterBar>
  );
}

const meta: Meta<typeof FilteredTraces> = {
  title: 'Pages/Traces/Filters',
  component: FilteredTraces,
  parameters: {
    layout: 'padded',
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const NoFilters: Story = {
  args: {
    initialFilters: {},
    traces: sampleTraces,
  },
};

export const SeveralActiveFilters: Story = {
  args: {
    initialFilters: {
      status: 'error',
      minDurationMs: 5000,
      minTokens: 1000,
      model: 'gpt-4o',
      conversationId: 'conv-7f3a',
    },
    initialTime: { preset: '6h' },
    traces: sampleTraces,
  },
};

// A custom window shows its start and end in the time chip and in the panel.
export const CustomTimeRange: Story = {
  args: {
    initialFilters: {},
    initialTime: {
      start: new Date(Date.now() - 3 * 60 * 60 * 1000).toISOString(),
      end: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
    },
    initialOpen: true,
    traces: sampleTraces,
  },
};

// Tool and MCP server chips, with the paired tool chip.
export const ToolAndMcpFilters: Story = {
  args: {
    initialFilters: { tool: 'search_web', toolError: true, mcpServer: 'github' },
    traces: [sampleTraces[1]],
  },
};

// The Filters drawer open under the Filters button.
export const FiltersDrawerOpen: Story = {
  args: {
    initialFilters: { status: 'error', minDurationMs: 5000, tool: 'reset_password' },
    initialOpen: true,
    traces: sampleTraces,
  },
};

// A pasted 2500 ms shows as its own pill; Custom opens the field prefilled with 2.5 s.
export const CustomValue: Story = {
  args: {
    initialFilters: { minDurationMs: 2500 },
    initialOpen: true,
    traces: sampleTraces,
  },
  play: async ({ canvasElement }) => {
    const latency = within(canvasElement).getByRole('group', { name: 'Latency at least' });
    await userEvent.click(within(latency).getByRole('button', { name: 'Custom' }));
  },
};

// Scrolled to the end of the list while the next page loads.
export const MidScroll: Story = {
  args: {
    initialFilters: {},
    traces: sampleTraces,
    hasMore: true,
    isLoadingMore: true,
  },
};

// A filtered page with no matches doesn't auto-load; the next page loads on click.
export const PausedOnEmptyFilteredPage: Story = {
  args: {
    initialFilters: { status: 'error', minSpanCount: 50 },
    traces: [],
    hasMore: true,
  },
};

export const LoadError: Story = {
  args: {
    initialFilters: {},
    traces: sampleTraces,
    hasMore: true,
    loadError: new Error('upstream timeout'),
  },
};
