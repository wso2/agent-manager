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

import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter, Route, Routes } from "react-router-dom";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useListMonitorRuns: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
}));

import { useListMonitorRuns } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import type { MonitorReadParams } from "@agent-management-platform/types";
import RunSummaryCard from "./RunSummaryCard";

// The monitor as its runs are read: by the IDs Agent Manager's monitor carries.
const READ = { orgName: "default", projName: "shop", agentId: "a-1", monitorId: "m-1" };

const RUN = {
  id: "r-1",
  evaluators: [],
  traceStart: "2026-12-01T00:00:00Z",
  traceEnd: "2026-12-01T01:00:00Z",
  status: "success",
  scores: [
    { evaluatorName: "Tone", level: "trace", count: 2, skippedCount: 0, aggregations: { mean: 0.5 } },
  ],
};

function setUp(
  scores: boolean,
  result: Record<string, unknown> = { data: { runs: [RUN], total: 1 } },
) {
  vi.mocked(useFeatureAccess).mockImplementation(
    (feature: string) => feature !== "score_read" || scores,
  );
  vi.mocked(useListMonitorRuns).mockReturnValue({
    isLoading: false,
    error: null,
    ...result,
  } as unknown as ReturnType<typeof useListMonitorRuns>);
}

const renderCard = (monitor: MonitorReadParams = READ) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={["/org/default/project/shop/agents/bot/environment/dev/monitors/tone"]}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/monitors/:monitorId"
            element={<RunSummaryCard monitor={monitor} />}
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

describe("RunSummaryCard", () => {
  beforeEach(() => vi.clearAllMocks());

  it("lists the last three runs with their scores", () => {
    setUp(true);
    renderCard();
    expect(useListMonitorRuns).toHaveBeenCalledWith(READ, { limit: 3 });
    expect(screen.getByText("Run Score")).toBeInTheDocument();
    expect(screen.getByText("50.00%")).toBeInTheDocument();
  });

  it("lists the runs without their scores to users who may not read scores", () => {
    setUp(false);
    renderCard();
    expect(screen.getByText("Window Start")).toBeInTheDocument();
    expect(screen.queryByText("Run Score")).not.toBeInTheDocument();
    expect(screen.queryByText("50.00%")).not.toBeInTheDocument();
  });

  it("waits for the page's monitor before saying there are no runs", () => {
    setUp(true, { data: undefined });
    renderCard({ ...READ, monitorId: undefined });
    expect(screen.queryByText("No runs yet")).not.toBeInTheDocument();
    expect(screen.queryByText("Failed to load latest runs.")).not.toBeInTheDocument();
  });

  it("says when the runs can't be loaded", () => {
    setUp(true, { data: undefined, error: new Error("boom") });
    renderCard();
    expect(screen.getByText("Failed to load latest runs.")).toBeInTheDocument();
  });
});
