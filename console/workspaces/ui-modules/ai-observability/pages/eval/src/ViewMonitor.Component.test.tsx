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
import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes, generatePath, useLocation } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  isControllerUnreachable: (e: { unreachable?: boolean } | null) => e?.unreachable === true,
  useEventsEnabled: vi.fn(),
  useGetMonitor: vi.fn(),
  useGroupedScores: vi.fn(),
  useListMonitorRuns: vi.fn(),
  useListMonitors: vi.fn(),
  useMonitorScores: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
}));
vi.mock("@agent-management-platform/views", () => ({
  PageLayout: (p: {
    title: ReactNode;
    titleTail?: ReactNode;
    actions?: ReactNode;
    children: ReactNode;
  }) => (
    <div>
      <h1>{p.title}</h1>
      {p.titleTail}
      {p.actions}
      {p.children}
    </div>
  ),
  StateNotice: (p: { title: string; description?: string; actions?: ReactNode }) => (
    <div>
      <p>{p.title}</p>
      <p>{p.description}</p>
      {p.actions}
    </div>
  ),
  TimeRangeSelector: () => <div>time range</div>,
  useTimeRangeParams: () => ({ hasCustomRange: false, handleCustomRangeApply: vi.fn() }),
  formatTraceWindow: (start: string, end: string) => `${start} to ${end}`,
  MONITOR_TIME_RANGE_OPTIONS: [{ value: "7d", label: "Last 7 days" }],
  scoreColor: () => "inherit",
}));
vi.mock("./subComponents/AgentPerformanceCard", () => ({
  default: (p: { radarChartData: Array<{ metric: string; current: number | null }> }) => (
    <div>
      radar
      {p.radarChartData.map((d) => (
        <span key={d.metric}>{`axis ${d.metric}: ${d.current}`}</span>
      ))}
    </div>
  ),
}));
vi.mock("./subComponents/EvaluationSummaryCard", () => ({
  default: (p: { averageScore: number | null; unscoredEvaluators?: string[] }) => (
    <div>
      {`average ${p.averageScore}`}
      <span>{`unscored ${(p.unscoredEvaluators ?? []).join(",")}`}</span>
    </div>
  ),
}));
vi.mock("./subComponents/RunSummaryCard", () => ({
  default: (p: { monitor: { monitorId?: string } }) => <div>{`run summary of ${p.monitor.monitorId}`}</div>,
}));
vi.mock("./subComponents/PerformanceByEvaluatorCard", () => ({
  default: (p: { monitor: { monitorId?: string } }) => <div>{`performance of ${p.monitor.monitorId}`}</div>,
}));
vi.mock("./subComponents/ScoreBreakdownCard", () => ({
  default: (p: { level: string }) => <div>{`breakdown ${p.level}`}</div>,
}));
vi.mock("./subComponents/MonitorRunList", () => ({ default: () => <div>run list</div> }));

import {
  useEventsEnabled,
  useGetMonitor,
  useGroupedScores,
  useListMonitorRuns,
  useListMonitors,
  useMonitorScores,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { ViewMonitorComponent } from "./ViewMonitor.Component";
import { formatNextRun } from "./utils/monitorFormUtils";

const monitorRoutes =
  absoluteRouteMap.children.org.children.projects.children.agents.children.environment
    .children.evaluation.children.monitor.children;
const PARAMS = { orgId: "default", projectId: "shop", agentId: "bot", envId: "dev", monitorId: "tone" };

// Runs and scores are read by the IDs the monitor carries.
const READ = { orgName: "default", projName: "shop", agentId: "a-1", monitorId: "m-1" };
// Each part of the page asks again on its own.
const refetch = { monitor: vi.fn(), scores: vi.fn(), agent: vi.fn(), llm: vi.fn() };
const mocked = <T,>(value: unknown) => value as T;

function setUp({
  scores,
  evaluators = [],
  failure,
  monitor = { id: "m-1", agentId: "a-1", name: "tone", displayName: "Tone check", type: "future" },
  loading = false,
  scoresError = null,
  runsError = null,
  run,
  events = true,
}: {
  scores: boolean;
  evaluators?: unknown[];
  failure?: string;
  monitor?: Record<string, unknown>;
  loading?: boolean;
  scoresError?: unknown;
  runsError?: unknown;
  run?: Record<string, unknown>;
  events?: boolean;
}) {
  vi.mocked(useFeatureAccess).mockImplementation(
    (feature: string) => scores || feature !== "score_read",
  );
  vi.mocked(useEventsEnabled).mockReturnValue(events);
  const latestRun = failure
    ? { id: "r-1", status: "failed", errorMessage: failure, scores: [] }
    : run;
  vi.mocked(useGetMonitor).mockReturnValue(
    mocked({
      data: { ...monitor, latestRun },
      refetch: refetch.monitor,
      isLoading: loading,
      isRefetching: false,
    }),
  );
  vi.mocked(useMonitorScores).mockReturnValue(
    mocked({
      data: scoresError ? undefined : { evaluators },
      error: scoresError,
      refetch: refetch.scores,
      isLoading: false,
      isRefetching: false,
    }),
  );
  vi.mocked(useListMonitorRuns).mockReturnValue(mocked({ error: runsError }));
  vi.mocked(useGroupedScores).mockImplementation((_params, query) =>
    mocked({
      data: undefined,
      isLoading: false,
      refetch: query.level === "agent" ? refetch.agent : refetch.llm,
    }),
  );
  vi.mocked(useListMonitors).mockReturnValue(
    mocked({
      data: { monitors: [{ name: "tone" }, { name: "help", displayName: "Helpfulness" }] },
    }),
  );
}

function Where() {
  const location = useLocation();
  return <div>{`at ${location.pathname}${location.search}`}</div>;
}

let client: QueryClient;

const renderPage = () => {
  client = new QueryClient();
  vi.spyOn(client, "invalidateQueries");
  return render(
    <ThemeProvider theme={createTheme()}>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[generatePath(monitorRoutes.view.path, PARAMS)]}>
          <Routes>
            <Route path={`${monitorRoutes.view.path}/*`} element={<ViewMonitorComponent />} />
            <Route path={monitorRoutes.compare.path} element={<Where />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </ThemeProvider>,
  );
};

/** Expects the monitor, its scores, both breakdowns, the runs and the chart asked again. */
function expectEverythingAskedAgain() {
  for (const fn of Object.values(refetch)) expect(fn).toHaveBeenCalledTimes(1);
  expect(client.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["monitor-runs"] });
  expect(client.invalidateQueries).toHaveBeenCalledWith({
    queryKey: ["monitor-scores-timeseries-batch"],
  });
}

const EVALUATORS = [
  { evaluatorName: "Tone", level: "agent", count: 4, skippedCount: 0, aggregations: { mean: 0.5 } },
  { evaluatorName: "Faith", level: "llm", count: 2, skippedCount: 1, aggregations: {} },
];

describe("ViewMonitorComponent", () => {
  beforeEach(() => vi.clearAllMocks());

  it("hides scores and Compare without the permission to read scores", () => {
    setUp({ scores: false });
    renderPage();
    expect(screen.getByText("Scores are hidden")).toBeInTheDocument();
    expect(screen.getByText("run summary of m-1")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Compare" })).not.toBeInTheDocument();
    expect(vi.mocked(useMonitorScores).mock.lastCall?.[2]).toEqual({ enabled: false });
  });

  it("says why the last run failed, from the monitor ACP returns", () => {
    setUp({ scores: true, evaluators: EVALUATORS, failure: "judge refused" });
    renderPage();
    expect(screen.getByText("The latest run failed: judge refused")).toBeInTheDocument();
  });

  it("says a historical monitor's results show when its first run ends", () => {
    setUp({ scores: true, monitor: { name: "tone", type: "past", traceStart: "A", traceEnd: "B" } });
    renderPage();
    expect(screen.getByText("No evaluation data yet")).toBeInTheDocument();
    expect(screen.getByText(/show here when its first run ends/)).toBeInTheDocument();
    expect(screen.queryByText(/Run this monitor/)).not.toBeInTheDocument();
  });

  it("shows the score cards and both breakdowns with scores", () => {
    setUp({ scores: true, evaluators: EVALUATORS });
    renderPage();
    expect(screen.getByText("radar")).toBeInTheDocument();
    expect(screen.getByText("average 0.5")).toBeInTheDocument();
    expect(screen.getByText("performance of m-1")).toBeInTheDocument();
    expect(screen.getByText("breakdown agent")).toBeInTheDocument();
    expect(screen.getByText("breakdown llm")).toBeInTheDocument();
    expect(screen.queryByText("Scores are hidden")).not.toBeInTheDocument();
    expect(vi.mocked(useMonitorScores).mock.lastCall?.[2]).toEqual({ enabled: true });
  });

  // An evaluator whose every result was skipped is named beside the average, which leaves it
  // out, and is left off the radar's shape instead of drawn at 0.
  it("names an evaluator with no scores and keeps it off the radar's shape", () => {
    setUp({ scores: true, evaluators: EVALUATORS });
    renderPage();
    expect(screen.getByText("unscored Faith")).toBeInTheDocument();
    expect(screen.getByText("axis Tone: 50")).toBeInTheDocument();
    expect(screen.getByText("axis Faith (no scores): null")).toBeInTheDocument();
  });

  it("compares with another monitor of the agent", () => {
    setUp({ scores: true, evaluators: EVALUATORS });
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    expect(screen.queryByRole("menuitem", { name: "tone" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("menuitem", { name: "Helpfulness" }));
    expect(
      screen.getByText(`at ${generatePath(monitorRoutes.compare.path, PARAMS)}?with=help`),
    ).toBeInTheDocument();
  });

  it("says when the agent has no other monitor to compare with", () => {
    setUp({ scores: true, evaluators: EVALUATORS });
    vi.mocked(useListMonitors).mockReturnValue(mocked({ data: { monitors: [{ name: "tone" }] } }));
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    const empty = screen.getByRole("menuitem", { name: "No other monitors for this agent" });
    expect(empty).toHaveAttribute("aria-disabled", "true");
  });

  it("reads runs and scores by the IDs the monitor carries", () => {
    setUp({ scores: true, evaluators: EVALUATORS });
    renderPage();
    expect(vi.mocked(useMonitorScores).mock.lastCall?.[0]).toEqual(READ);
    expect(vi.mocked(useListMonitorRuns).mock.lastCall?.[0]).toEqual(READ);
    const levels = vi.mocked(useGroupedScores).mock.calls.map(([params, query]) => {
      expect(params).toEqual(READ);
      return query.level;
    });
    expect(new Set(levels)).toEqual(new Set(["agent", "llm"]));
  });

  it("refreshes the monitor and its scores", () => {
    setUp({ scores: true, evaluators: EVALUATORS });
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expectEverythingAskedAgain();
  });

  it("says when a started future monitor runs next, and nothing without the time", () => {
    const next = "2026-12-18T09:30:00Z";
    setUp({ scores: true, monitor: { id: "m-1", agentId: "a-1", name: "tone", type: "future", nextRunTime: next } });
    const { unmount } = renderPage();
    expect(screen.getByText(`Next run ${formatNextRun(next)}`)).toBeInTheDocument();
    unmount();
    setUp({ scores: true, monitor: { name: "tone", type: "past", traceStart: "A", traceEnd: "B" } });
    renderPage();
    expect(screen.queryByText(/^Next run/)).not.toBeInTheDocument();
  });

  it("asks again only for the score queries that are on", () => {
    setUp({ scores: true, evaluators: EVALUATORS.filter((e) => e.level === "agent") });
    const { unmount } = renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(refetch.scores).toHaveBeenCalledTimes(1);
    expect(refetch.agent).toHaveBeenCalledTimes(1);
    expect(refetch.llm).not.toHaveBeenCalled();
    unmount();
    vi.clearAllMocks();
    // Without score permission, Try again asks for the monitor and its runs only.
    setUp({ scores: false, evaluators: EVALUATORS, runsError: { unreachable: true } });
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(refetch.monitor).toHaveBeenCalledTimes(1);
    expect(client.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["monitor-runs"] });
    expect(refetch.scores).not.toHaveBeenCalled();
    expect(refetch.agent).not.toHaveBeenCalled();
    expect(refetch.llm).not.toHaveBeenCalled();
  });

  it("says a new continuous monitor is scheduled", () => {
    setUp({ scores: true });
    renderPage();
    expect(screen.getByText("Your monitor is scheduled")).toBeInTheDocument();
  });

  it("says once that observability-controller isn't answering, in place of the scores", () => {
    const noAnswer = { unreachable: true };
    setUp({ scores: true, evaluators: EVALUATORS, failure: "judge refused", scoresError: noAnswer });
    renderPage();
    expect(screen.getByText("The observability data plane isn't answering")).toBeInTheDocument();
    expect(screen.getByText("The latest run failed: judge refused")).toBeInTheDocument();
    expect(screen.queryByText("radar")).not.toBeInTheDocument();
    expect(screen.queryByText(/run summary/)).not.toBeInTheDocument();
    // The notice's Try again is the one way to ask again.
    expect(screen.queryByRole("button", { name: "Refresh" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    // With no scores there are no levels, so the breakdowns wait for the scores to load.
    expect(refetch.monitor).toHaveBeenCalledTimes(1);
    expect(refetch.scores).toHaveBeenCalledTimes(1);
    expect(refetch.agent).not.toHaveBeenCalled();
    expect(refetch.llm).not.toHaveBeenCalled();
    expect(client.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["monitor-runs"] });
  });

  it("says it too when only the runs fail to answer, and not for a refusal", () => {
    setUp({ scores: false, runsError: { unreachable: true } });
    const { unmount } = renderPage();
    expect(screen.getByText("The observability data plane isn't answering")).toBeInTheDocument();
    expect(screen.queryByText("Scores are hidden")).not.toBeInTheDocument();
    unmount();
    setUp({ scores: true, evaluators: EVALUATORS, scoresError: { status: 403 } });
    renderPage();
    expect(screen.queryByText("The observability data plane isn't answering")).not.toBeInTheDocument();
  });

  // A monitor whose Accuracy has a rule; its last run is held by ACP.
  const ALERTING = {
    id: "m-1",
    agentId: "a-1",
    name: "tone",
    displayName: "Tone check",
    type: "future",
    evaluators: [
      { identifier: "accuracy", displayName: "Accuracy", alertBelow: 0.8 },
      { identifier: "helpful", displayName: "Helpful" },
    ],
    alertChannels: ["ops-alerts"],
  };
  const LAST_RUN = {
    id: "r-2",
    status: "success",
    scores: [
      { evaluatorName: "Accuracy", level: "trace", count: 4, skippedCount: 0, aggregations: { mean: 0.725 } },
      { evaluatorName: "Helpful", level: "trace", count: 4, skippedCount: 0, aggregations: { mean: 0.5 } },
    ],
  };

  it("shows each rule next to the last run's mean, while observability-controller is away", () => {
    setUp({ scores: true, monitor: ALERTING, run: LAST_RUN, scoresError: { unreachable: true } });
    renderPage();
    expect(screen.getByText("The observability data plane isn't answering")).toBeInTheDocument();
    const card = within(screen.getByText("Alert rules").closest(".MuiCard-root") as HTMLElement);
    expect(card.getByText("ops-alerts")).toBeInTheDocument();
    const row = within(card.getByText("Accuracy").closest("tr") as HTMLElement);
    expect(row.getByText("80%")).toBeInTheDocument();
    expect(row.getByText("72.5%")).toBeInTheDocument();
    expect(row.getByText("Under the rule")).toBeInTheDocument();
    // An evaluator without a rule isn't listed.
    expect(card.queryByText("Helpful")).not.toBeInTheDocument();
  });

  it("shows the rules without means to users who can't read scores, and none with events off", () => {
    setUp({ scores: false, monitor: ALERTING, run: LAST_RUN });
    const { unmount } = renderPage();
    const card = within(screen.getByText("Alert rules").closest(".MuiCard-root") as HTMLElement);
    expect(card.getByText("80%")).toBeInTheDocument();
    expect(card.queryByText("72.5%")).not.toBeInTheDocument();
    expect(card.queryByText("Latest run mean")).not.toBeInTheDocument();
    unmount();
    setUp({ scores: true, monitor: ALERTING, run: LAST_RUN, events: false });
    renderPage();
    expect(screen.queryByText("Alert rules")).not.toBeInTheDocument();
  });

  it("shows a historical monitor's trace window", () => {
    setUp({
      scores: true,
      evaluators: EVALUATORS,
      monitor: { name: "tone", type: "past", traceStart: "A", traceEnd: "B" },
    });
    renderPage();
    expect(screen.getByText("Historical")).toBeInTheDocument();
    expect(screen.getByText("A to B")).toBeInTheDocument();
    expect(vi.mocked(useMonitorScores).mock.lastCall?.[1]).toEqual({ startTime: "A", endTime: "B" });
  });
});
