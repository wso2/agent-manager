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

import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { TraceListTimeRange } from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  isQueryUnreachable: (e: { unreachable?: boolean } | null) => e?.unreachable === true,
  useListMonitors: vi.fn(),
  useMonitorScores: vi.fn(),
}));
let scoreAccess = true;
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: () => scoreAccess,
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  NESTED_CARD_SX: {},
  DonutIcon: () => null,
  getDonutColorForPercent: () => "green",
  SectionHeader: (p: { title: string }) => <h2>{p.title}</h2>,
}));

import { useListMonitors, useMonitorScores } from "@agent-management-platform/api-client";
import { EnvMonitorsSection } from "./EnvMonitorsSection";

const monitor = (id: string, displayName: string) => ({
  id,
  name: id,
  displayName,
  type: "future",
  agentId: "a-1",
  evaluators: [],
});
const MONITORS = [monitor("m-1", "Tone check"), monitor("m-2", "Helpfulness")];
const MEANS: Record<string, number> = { "m-1": 0.5, "m-2": 0.25 };
const refetch = vi.fn();
const mocked = <T,>(value: unknown) => value as T;

function setUp(error: unknown = null, monitors: unknown[] = MONITORS) {
  vi.mocked(useListMonitors).mockReturnValue(mocked({ data: { monitors }, isLoading: false }));
  vi.mocked(useMonitorScores).mockImplementation((params, _query, options) =>
    mocked({
      data: error || !options?.enabled
        ? undefined
        : { evaluators: [{ aggregations: { mean: MEANS[params.monitorId ?? ""] } }] },
      error: options?.enabled ? error : null,
      isLoading: false,
      refetch,
    }),
  );
}

let client: QueryClient;

const renderSection = () =>
  render(
    <QueryClientProvider client={client}>
      <ThemeProvider theme={createTheme()}>
        <MemoryRouter>
          <EnvMonitorsSection orgId="default" projectId="shop" agentId="bot" envId="dev" />
        </MemoryRouter>
      </ThemeProvider>
    </QueryClientProvider>,
  );

describe("EnvMonitorsSection", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    scoreAccess = true;
    client = new QueryClient();
  });

  it("shows each monitor's score over seven days, read by the IDs it carries", () => {
    setUp();
    renderSection();
    expect(screen.getByText("50.00%")).toBeInTheDocument();
    expect(screen.getByText("25.00%")).toBeInTheDocument();
    expect(useMonitorScores).toHaveBeenCalledWith(
      { orgName: "default", projName: "shop", agentId: "a-1", monitorId: "m-2" },
      { timeRange: TraceListTimeRange.SEVEN_DAYS },
      { enabled: true },
    );
  });

  it("says once that observability-query isn't answering, above the tiles", () => {
    setUp({ unreachable: true });
    const invalidate = vi.spyOn(client, "invalidateQueries");
    renderSection();
    expect(screen.getByText("The observability data plane isn't answering")).toBeInTheDocument();
    expect(screen.getByText("Tone check")).toBeInTheDocument();
    expect(screen.getByText("Helpfulness")).toBeInTheDocument();
    expect(screen.getAllByText("—")).toHaveLength(2);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["monitor-scores"] });
    expect(refetch).not.toHaveBeenCalled();
  });

  it("asks for no score and shows no notice without score access", () => {
    scoreAccess = false;
    setUp({ unreachable: true });
    renderSection();
    expect(screen.queryByText("The observability data plane isn't answering")).not.toBeInTheDocument();
    expect(screen.getByText("Tone check")).toBeInTheDocument();
    for (const call of vi.mocked(useMonitorScores).mock.calls) {
      expect(call[2]).toEqual({ enabled: false });
    }
  });

  it("keeps the tiles for any other failure", () => {
    setUp({ status: 403 });
    renderSection();
    expect(screen.queryByText("The observability data plane isn't answering")).not.toBeInTheDocument();
    expect(screen.getByText("Tone check")).toBeInTheDocument();
    expect(screen.getAllByText("—")).toHaveLength(2);
  });

  it("renders nothing when the agent has no monitors", () => {
    setUp(null, []);
    const { container } = renderSection();
    expect(container).toBeEmptyDOMElement();
  });
});
