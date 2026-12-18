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
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter, Route, Routes } from "react-router-dom";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  isControllerUnreachable: (e: { unreachable?: boolean } | null) => e?.unreachable === true,
  useListMonitorRuns: vi.fn(),
  useGetMonitorRun: vi.fn(),
  useRerunMonitor: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
}));
vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@agent-management-platform/views")>()),
  DrawerWrapper: (p: { open: boolean; children: ReactNode }) =>
    p.open ? <div role="dialog">{p.children}</div> : null,
  DrawerHeader: (p: { title: string }) => <h2>{p.title}</h2>,
  DrawerContent: (p: { children: ReactNode }) => <div>{p.children}</div>,
}));

import {
  useGetMonitorRun,
  useListMonitorRuns,
  useRerunMonitor,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import type { MonitorReadParams } from "@agent-management-platform/types";
import MonitorRunList from "./MonitorRunList";

// The monitor as its runs are read: by the IDs Agent Manager's monitor carries.
const MONITOR = { orgName: "default", projName: "shop", agentId: "a-1", monitorId: "m-1" };
// The same monitor by name, as Agent Manager reruns its runs.
const MONITOR_PATH = { orgName: "default", projName: "shop", agentName: "bot", monitorName: "tone" };
const rerun = vi.fn();
const refetch = vi.fn();
const mocked = <T,>(value: unknown) => value as T;

const run = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  evaluators: [{ identifier: "tone", displayName: "Tone" }],
  traceStart: "2026-12-01T00:00:00Z",
  traceEnd: "2026-12-01T01:00:00Z",
  startedAt: "2026-12-01T01:00:00Z",
  completedAt: "2026-12-01T01:02:00Z",
  status: "success",
  scores: [],
  ...extra,
});

function setUp({
  runs = [run("r-1")],
  opened,
  execute = true,
  scores = true,
  error = null,
}: {
  runs?: unknown[];
  opened?: unknown;
  execute?: boolean;
  scores?: boolean;
  error?: unknown;
} = {}) {
  vi.mocked(useFeatureAccess).mockImplementation((feature: string) =>
    feature === "monitor_execute" ? execute : feature !== "score_read" || scores,
  );
  vi.mocked(useListMonitorRuns).mockReturnValue(
    mocked({
      data: error ? undefined : { runs, total: runs.length },
      isLoading: false,
      error,
      refetch,
    }),
  );
  vi.mocked(useGetMonitorRun).mockReturnValue(mocked({ data: opened }));
  vi.mocked(useRerunMonitor).mockReturnValue(mocked({ mutate: rerun, isPending: false }));
}

const renderList = (search = "", monitor: MonitorReadParams = MONITOR) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={[`/org/default/project/shop/agents/bot/monitors/tone${search}`]}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/monitors/:monitorId"
            element={<MonitorRunList monitor={monitor} monitorPath={MONITOR_PATH} />}
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

describe("MonitorRunList", () => {
  beforeEach(() => vi.clearAllMocks());

  it("lists the monitor's runs by its IDs, a page at a time", () => {
    setUp();
    renderList();
    expect(useListMonitorRuns).toHaveBeenCalledWith(MONITOR, { limit: 5, offset: 0 });
    expect(screen.getByText("Tone")).toBeInTheDocument();
    expect(useGetMonitorRun).toHaveBeenLastCalledWith({ ...MONITOR, runId: undefined });
  });

  it("waits for the page's monitor before saying there are no runs", () => {
    setUp({ runs: [] });
    renderList("", { ...MONITOR, monitorId: undefined });
    expect(screen.queryByText("No runs yet")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Refresh monitor runs" })).toBeDisabled();
  });

  it("reruns a run through Agent Manager, by the monitor's name", () => {
    setUp();
    renderList();
    fireEvent.click(screen.getByRole("button", { name: "Re-run this evaluation" }));
    expect(rerun).toHaveBeenCalledWith({ ...MONITOR_PATH, runId: "r-1" });
  });

  it("offers no rerun without the execute permission", () => {
    setUp({ execute: false });
    renderList();
    expect(screen.queryByRole("button", { name: "Re-run this evaluation" })).not.toBeInTheDocument();
  });

  it("opens a run that is not on this page, read on its own", () => {
    setUp({ opened: run("r-9", { status: "failed", errorMessage: "no runner took the run" }) });
    renderList("?runId=r-9");
    expect(useGetMonitorRun).toHaveBeenLastCalledWith({ ...MONITOR, runId: "r-9" });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(screen.getByText("Run Details")).toBeInTheDocument();
    expect(screen.getByText("no runner took the run")).toBeInTheDocument();
  });

  const SCORED = {
    scores: [
      { evaluatorName: "Tone", level: "trace", count: 4, skippedCount: 0, aggregations: { mean: 0.8 } },
    ],
  };

  it("shows each run's score and the open run's scores to users who may read scores", () => {
    setUp({ runs: [run("r-1", SCORED)], opened: run("r-1", SCORED) });
    renderList("?runId=r-1");
    expect(screen.getByText("Score")).toBeInTheDocument();
    expect(screen.getAllByText("80.0%").length).toBeGreaterThan(0);
    expect(screen.getByRole("tab", { name: "Scores" })).toBeInTheDocument();
    expect(screen.getByText("Avg Score")).toBeInTheDocument();
  });

  it("hides every run score without the permission to read scores", () => {
    setUp({ runs: [run("r-1", SCORED)], opened: run("r-1", SCORED), scores: false });
    renderList("?runId=r-1");
    expect(screen.getByText("Run Details")).toBeInTheDocument();
    expect(screen.queryByText("Score")).not.toBeInTheDocument();
    expect(screen.queryByText("80.0%")).not.toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "Scores" })).not.toBeInTheDocument();
    expect(screen.queryByText("Avg Score")).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Evaluator Configs" })).toBeInTheDocument();
  });

  it("says observability-controller isn't answering, and tries again", () => {
    setUp({ error: Object.assign(new Error("not reachable"), { unreachable: true }) });
    renderList();
    expect(screen.getByText("The observability data plane isn't answering")).toBeInTheDocument();
    expect(screen.queryByText("not reachable")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(refetch).toHaveBeenCalled();
  });

  it("shows any other failure as it is", () => {
    setUp({ error: new Error("The permission to read traces is required") });
    renderList();
    expect(screen.getByText("The permission to read traces is required")).toBeInTheDocument();
    expect(screen.queryByText("The observability data plane isn't answering")).not.toBeInTheDocument();
  });

  it("says when there are no runs yet", () => {
    setUp({ runs: [] });
    renderList();
    expect(screen.getByText("No runs yet")).toBeInTheDocument();
  });
});
