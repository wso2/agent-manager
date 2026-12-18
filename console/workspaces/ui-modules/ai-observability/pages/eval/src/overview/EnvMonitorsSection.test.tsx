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
  isControllerUnreachable: (e: { unreachable?: boolean } | null) => e?.unreachable === true,
  useListMonitors: vi.fn(),
  useMonitorScores: vi.fn(),
}));
const access = vi.hoisted(() => ({ denied: new Set<string>() }));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (permission: string) => !access.denied.has(permission),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  OverviewCardHeader: (p: { title: string; actionHref?: string }) => (
    <div>
      <h2>{p.title}</h2>
      {p.actionHref && <a href={p.actionHref}>View</a>}
    </div>
  ),
  OverviewCardLoading: (p: { label: string }) => <div role="progressbar" aria-label={p.label} />,
  OverviewEmptyState: (p: { title: string; action?: { label: string; href: string } }) => (
    <div>
      <p>{p.title}</p>
      {p.action && <a href={p.action.href}>{p.action.label}</a>}
    </div>
  ),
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
    access.denied.clear();
    client = new QueryClient();
  });

  it("shows each monitor's score over seven days, read by the IDs it carries", () => {
    setUp();
    renderSection();
    expect(screen.getByText("50%")).toBeInTheDocument();
    expect(screen.getByText("25%")).toBeInTheDocument();
    expect(useMonitorScores).toHaveBeenCalledWith(
      { orgName: "default", projName: "shop", agentId: "a-1", monitorId: "m-2" },
      { timeRange: TraceListTimeRange.SEVEN_DAYS },
      { enabled: true },
    );
  });

  it("averages the scores and counts the monitors below the target", () => {
    setUp();
    renderSection();
    // (50 + 25) / 2, rounded.
    expect(screen.getByText("38%")).toBeInTheDocument();
    expect(screen.getByText("2 below 80%")).toBeInTheDocument();
  });

  it("marks monitors continuous or historical and links each to its page", () => {
    setUp(null, [monitor("m-1", "Tone check"), { ...monitor("m-2", "Helpfulness"), type: "past" }]);
    renderSection();
    const rows = screen.getAllByTestId("monitor-row");
    expect(rows[0]).toHaveAttribute(
      "href",
      "/org/default/project/shop/agents/bot/environment/dev/evaluation/monitor/view/m-1",
    );
    expect(screen.getByText("Continuous")).toBeInTheDocument();
    expect(screen.getByText("Historical")).toBeInTheDocument();
  });

  it("says once that observability-controller isn't answering, above the rows", () => {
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
    access.denied.add("score_read");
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
    // Each monitor's score and the average.
    expect(screen.getAllByText("—")).toHaveLength(3);
  });

  it("shows a spinner, and no link yet, while the monitors load", () => {
    setUp(null, []);
    vi.mocked(useListMonitors).mockReturnValue(mocked({ data: undefined, isLoading: true }));
    renderSection();
    expect(screen.getByRole("progressbar", { name: "Loading evaluations" })).toBeInTheDocument();
    expect(screen.queryByText("No monitors yet")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "View" })).not.toBeInTheDocument();
  });

  it("offers to create a monitor when the agent has none", () => {
    setUp(null, []);
    renderSection();
    expect(screen.getByText("No monitors yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Create monitor" })).toHaveAttribute(
      "href",
      "/org/default/project/shop/agents/bot/environment/dev/evaluation/monitor/create",
    );
    // One way in: the create button, not the header's link as well.
    expect(screen.queryByRole("link", { name: "View" })).not.toBeInTheDocument();
  });

  it("offers no create button to users who may not write monitors", () => {
    access.denied.add("monitor_write");
    setUp(null, []);
    renderSection();
    expect(screen.getByText("No monitors yet")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Create monitor" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View" })).toHaveAttribute(
      "href",
      "/org/default/project/shop/agents/bot/environment/dev/evaluation/monitor",
    );
  });

  it("says the list failed instead of offering to create one", () => {
    vi.mocked(useListMonitors).mockReturnValue(
      mocked({ data: undefined, isLoading: false, isError: true }),
    );
    vi.mocked(useMonitorScores).mockReturnValue(mocked({ data: undefined, isLoading: false }));
    renderSection();
    expect(screen.getByRole("alert")).toHaveTextContent("Couldn't load the agent's monitors");
    expect(screen.queryByText("No monitors yet")).not.toBeInTheDocument();
  });
});
