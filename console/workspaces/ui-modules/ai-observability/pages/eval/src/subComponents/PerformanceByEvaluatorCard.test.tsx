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
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { TraceListTimeRange } from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useMonitorScoresTimeSeriesForEvaluators: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
}));
// The chart shows its rows and its first tick, as text.
vi.mock("@wso2/oxygen-ui-charts-react", () => ({
  LineChart: (p: { data: Array<Record<string, number>>; children: ReactNode }) => (
    <div>
      <p>{`rows ${JSON.stringify(p.data)}`}</p>
      {p.children}
    </div>
  ),
  XAxis: (p: { tickFormatter: (epoch: number) => string }) => (
    <p>{`tick ${p.tickFormatter(Date.UTC(2026, 11, 1, 10, 30))}`}</p>
  ),
  ChartTooltip: () => null,
}));

import { useMonitorScoresTimeSeriesForEvaluators } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import PerformanceByEvaluatorCard from "./PerformanceByEvaluatorCard";

// The monitor as its scores are read: by the IDs Agent Manager's monitor carries.
const MONITOR = { orgName: "default", projName: "shop", agentId: "a-1", monitorId: "m-1" };
const EVALUATORS = [{ name: "Tone", level: "trace" as const }];
const T1 = "2026-12-01T10:30:00Z";

function setUp(granularity: string | undefined, scores = true) {
  vi.mocked(useFeatureAccess).mockReturnValue(scores);
  vi.mocked(useMonitorScoresTimeSeriesForEvaluators).mockReturnValue({
    data: granularity
      ? {
          monitorId: "m-1",
          granularity,
          evaluators: [
            {
              evaluatorName: "Tone",
              points: [{ timestamp: T1, count: 2, skippedCount: 0, aggregations: { mean: 0.25 } }],
            },
          ],
        }
      : undefined,
    isLoading: false,
  } as unknown as ReturnType<typeof useMonitorScoresTimeSeriesForEvaluators>);
}

const renderCard = (props: { traceStart?: string; traceEnd?: string } = {}) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={["/org/default/project/shop/agents/bot/environment/dev/monitors/tone"]}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/monitors/:monitorId"
            element={
              <PerformanceByEvaluatorCard
                monitor={MONITOR}
                evaluators={EVALUATORS}
                timeRange={TraceListTimeRange.SEVEN_DAYS}
                {...props}
              />
            }
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

describe("PerformanceByEvaluatorCard", () => {
  beforeEach(() => vi.clearAllMocks());

  it("asks for the evaluators over the window and leaves the granularity to the server", () => {
    setUp("hour");
    renderCard({ traceStart: "A", traceEnd: "B" });
    const [params, query, options] =
      vi.mocked(useMonitorScoresTimeSeriesForEvaluators).mock.lastCall ?? [];
    expect(params).toEqual(MONITOR);
    expect(query).toEqual({ startTime: "A", endTime: "B", evaluators: ["Tone"] });
    expect(query).not.toHaveProperty("granularity");
    expect(options).toEqual({ enabled: true });
  });

  it("plots each point as a percentage", () => {
    setUp("trace");
    renderCard();
    expect(
      screen.getByText(`rows ${JSON.stringify([{ x: Date.parse(T1), Tone: 25 }])}`),
    ).toBeInTheDocument();
  });

  it.each([
    ["trace", true],
    ["minute", true],
    ["hour", true],
    ["day", false],
    ["week", false],
  ])("labels %s points with a time of day: %s", (granularity, withTime) => {
    setUp(granularity);
    renderCard();
    const tick = screen.getByText(/^tick /).textContent ?? "";
    expect(/\d\d:\d\d$/.test(tick)).toBe(withTime);
  });

  it("asks nothing without the permission to read scores", () => {
    setUp(undefined, false);
    renderCard();
    expect(vi.mocked(useMonitorScoresTimeSeriesForEvaluators).mock.lastCall?.[2]).toEqual({
      enabled: false,
    });
    expect(screen.getByText("No trend data")).toBeInTheDocument();
  });
});
