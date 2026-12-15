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

import type { ReactNode } from "react";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter, Route, Routes, generatePath } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useGetMonitor: () => ({ data: { name: "tone" }, isLoading: false }),
  useListMonitors: () => ({ data: { monitors: [] } }),
  useMonitorScores: vi.fn(() => ({ data: undefined, isLoading: false })),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
}));
vi.mock("@agent-management-platform/views", () => ({
  PageLayout: (p: { title: ReactNode; children: ReactNode }) => (
    <div>
      <h1>{p.title}</h1>
      {p.children}
    </div>
  ),
  StateNotice: (p: { title: string; description?: string }) => (
    <div>
      <p>{p.title}</p>
      <p>{p.description}</p>
    </div>
  ),
  formatTraceWindow: (start: string, end: string) => `${start} to ${end}`,
  MONITOR_TIME_RANGE_OPTIONS: [{ value: "7d", label: "Last 7 days" }],
}));

import { useMonitorScores } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { CompareMonitorComponent } from "./CompareMonitor.Component";

const comparePath =
  absoluteRouteMap.children.org.children.projects.children.agents.children.environment
    .children.evaluation.children.monitor.children.compare.path;
const PARAMS = { orgId: "default", projectId: "shop", agentId: "bot", envId: "dev", monitorId: "tone" };

const renderPage = () =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={[generatePath(comparePath, PARAMS)]}>
        <Routes>
          <Route path={comparePath} element={<CompareMonitorComponent />} />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

describe("CompareMonitorComponent", () => {
  beforeEach(() => vi.clearAllMocks());

  it("says scores are hidden, and asks for none, without the permission to read scores", () => {
    vi.mocked(useFeatureAccess).mockImplementation((feature: string) => feature !== "score_read");
    renderPage();
    expect(screen.getByText("Scores are hidden")).toBeInTheDocument();
    expect(
      screen.getByText("Comparing monitors needs the permissions to read scores and traces."),
    ).toBeInTheDocument();
    expect(vi.mocked(useMonitorScores).mock.calls.every((call) => call[2]?.enabled === false)).toBe(
      true,
    );
  });

  it("asks for scores with the permission", () => {
    vi.mocked(useFeatureAccess).mockReturnValue(true);
    renderPage();
    expect(screen.queryByText("Scores are hidden")).not.toBeInTheDocument();
    expect(screen.getByText(/No comparison monitor selected/)).toBeInTheDocument();
    expect(vi.mocked(useMonitorScores).mock.lastCall?.[2]).toEqual({ enabled: true });
  });
});
