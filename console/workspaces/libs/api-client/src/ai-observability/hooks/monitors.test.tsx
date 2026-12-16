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

import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TraceListTimeRange } from "@agent-management-platform/types";
import { renderHook, waitFor, type RenderedHook } from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({ getToken: async () => "tok" }));
const reader = vi.hoisted(() => vi.fn());
const api = vi.hoisted(() => ({
  listMonitors: vi.fn(),
  listMonitorRuns: vi.fn(),
  getMonitorRun: vi.fn(),
  rerunMonitor: vi.fn(),
  getMonitor: vi.fn(),
  getMonitorScores: vi.fn(),
  getMonitorScoresTimeSeries: vi.fn(),
  getGroupedScores: vi.fn(),
}));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("./traceAccess", () => ({ useTraceReaders: () => () => reader }));
vi.mock("../apis/monitors", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../apis/monitors")>()),
  ...api,
}));

import {
  useGetMonitor,
  useGetMonitorRun,
  useGroupedScores,
  useListMonitorRuns,
  useListMonitors,
  useMonitorScores,
  useMonitorScoresTimeSeriesForEvaluators,
  useRerunMonitor,
} from "./monitors";

const MONITOR = { orgName: "default", projName: "shop", agentName: "bot", monitorName: "tone" };
const WINDOW = { startTime: "2026-12-01T00:00:00Z", endTime: "2026-12-02T00:00:00Z" };

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.clearAllMocks();
});

describe("monitor score hooks", () => {
  it("look the monitor's ID up by name, then read its scores from observability-query", async () => {
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    api.getMonitorScores.mockResolvedValue({ monitorId: "m-1", evaluators: [] });
    const r = await renderHook(() => useMonitorScores(MONITOR, WINDOW));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.getMonitor).toHaveBeenCalledWith(MONITOR, ui.getToken);
    expect(api.getMonitorScores).toHaveBeenCalledWith("m-1", WINDOW, reader);
  });

  it("ask nothing without the permission to read scores", async () => {
    rendered = await renderHook(() => useMonitorScores(MONITOR, WINDOW, { enabled: false }));
    rendered.unmount();
    rendered = await renderHook(() =>
      useMonitorScoresTimeSeriesForEvaluators(
        MONITOR,
        { ...WINDOW, evaluators: ["Tone"] },
        { enabled: false },
      ),
    );
    rendered.unmount();
    rendered = await renderHook(() => useGroupedScores(MONITOR, { ...WINDOW, level: "llm" }, { enabled: false }));
    expect(api.getMonitor).not.toHaveBeenCalled();
    expect(api.getMonitorScores).not.toHaveBeenCalled();
    expect(api.getMonitorScoresTimeSeries).not.toHaveBeenCalled();
    expect(api.getGroupedScores).not.toHaveBeenCalled();
  });

  it("ask nothing without a window or a monitor name", async () => {
    rendered = await renderHook(() => useMonitorScores(MONITOR, {}));
    rendered.unmount();
    const unnamed = { ...MONITOR, monitorName: undefined };
    rendered = await renderHook(() => useMonitorScores(unnamed, WINDOW));
    expect(api.getMonitor).not.toHaveBeenCalled();
  });

  it("send each evaluator once in the time series", async () => {
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    api.getMonitorScoresTimeSeries.mockResolvedValue({ monitorId: "m-1", evaluators: [] });
    const r = await renderHook(() =>
      useMonitorScoresTimeSeriesForEvaluators(MONITOR, { ...WINDOW, evaluators: ["Tone", "Tone", "Help"] }),
    );
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.getMonitorScoresTimeSeries).toHaveBeenCalledWith(
      "m-1",
      { ...WINDOW, evaluators: ["Tone", "Help"] },
      reader,
    );
  });
});

describe("monitor and run hooks", () => {
  const AGENT = { orgName: "default", projName: "shop", agentName: "bot" };

  it("list an agent's monitors, and read one by name", async () => {
    api.listMonitors.mockResolvedValue({ monitors: [], total: 0 });
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    const list = await renderHook(() => useListMonitors(AGENT));
    await waitFor(() => list.result.current.isSuccess);
    list.unmount();
    const r = await renderHook(() => useGetMonitor(MONITOR));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.listMonitors).toHaveBeenCalledWith(AGENT, ui.getToken);
    expect(api.getMonitor).toHaveBeenCalledWith(MONITOR, ui.getToken);
  });

  it("ask nothing without the agent", async () => {
    rendered = await renderHook(() => useListMonitors({ ...AGENT, agentName: "" }));
    expect(api.listMonitors).not.toHaveBeenCalled();
  });

  it("list a monitor's runs from observability-query by the monitor's ID", async () => {
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    api.listMonitorRuns.mockResolvedValue({ runs: [], total: 0 });
    const r = await renderHook(() => useListMonitorRuns(MONITOR, { limit: 1 }));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.getMonitor).toHaveBeenCalledWith(MONITOR, ui.getToken);
    expect(api.listMonitorRuns).toHaveBeenCalledWith("m-1", { limit: 1 }, reader);
  });

  it("read one run, looking the monitor up without the run's ID", async () => {
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    api.getMonitorRun.mockResolvedValue({ id: "r-1", status: "success" });
    const r = await renderHook(() => useGetMonitorRun({ ...MONITOR, runId: "r-1" }));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.getMonitor).toHaveBeenCalledWith(MONITOR, ui.getToken);
    expect(api.getMonitorRun).toHaveBeenCalledWith("m-1", "r-1", reader);
  });

  it("read no run while none is open", async () => {
    rendered = await renderHook(() => useGetMonitorRun({ ...MONITOR, runId: undefined }));
    expect(api.getMonitorRun).not.toHaveBeenCalled();
  });

  it("rerun a run in observability-query", async () => {
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    api.rerunMonitor.mockResolvedValue({ id: "r-2", status: "pending" });
    const r = await renderHook(() => useRerunMonitor());
    rendered = r;
    await act(async () => {
      await r.result.current.mutateAsync({ ...MONITOR, runId: "r-1" });
    });
    expect(api.rerunMonitor).toHaveBeenCalledWith("m-1", "r-1", reader);
  });

  it("answer an empty time series without asking when no evaluator is named", async () => {
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    const r = await renderHook(() =>
      useMonitorScoresTimeSeriesForEvaluators(MONITOR, { ...WINDOW, evaluators: [""] }),
    );
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(r.result.current.data).toEqual({ monitorId: "m-1", granularity: "trace", evaluators: [] });
    expect(api.getMonitorScoresTimeSeries).not.toHaveBeenCalled();
  });

  it("turn a time range into a window for grouped scores", async () => {
    api.getMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    api.getGroupedScores.mockResolvedValue({ level: "agent", groups: [] });
    const r = await renderHook(() =>
      useGroupedScores(MONITOR, { level: "agent", timeRange: TraceListTimeRange.ONE_DAY }),
    );
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    const [id, query, using] = api.getGroupedScores.mock.calls[0];
    expect(id).toBe("m-1");
    expect(query.level).toBe("agent");
    expect(Date.parse(query.endTime) - Date.parse(query.startTime)).toBe(24 * 60 * 60 * 1000);
    expect(using).toBe(reader);
  });
});
