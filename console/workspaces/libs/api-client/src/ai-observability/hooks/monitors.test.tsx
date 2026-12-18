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

const ui = vi.hoisted(() => ({ getToken: async () => "tok", pushSnackBar: vi.fn() }));
const reader = vi.hoisted(() => vi.fn());
const readerFor = vi.hoisted(() => vi.fn(() => reader));
const api = vi.hoisted(() => ({
  listMonitors: vi.fn(),
  listMonitorRuns: vi.fn(),
  getMonitorRun: vi.fn(),
  rerunMonitor: vi.fn(),
  getMonitor: vi.fn(),
  createMonitor: vi.fn(),
  updateMonitor: vi.fn(),
  getMonitorScores: vi.fn(),
  getMonitorScoresTimeSeries: vi.fn(),
  getGroupedScores: vi.fn(),
}));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("./traceAccess", () => ({ useTraceReadersById: () => readerFor }));
vi.mock("../apis/monitors", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../apis/monitors")>()),
  ...api,
}));

import {
  useCreateMonitor,
  useGetMonitor,
  useGetMonitorRun,
  useGroupedScores,
  useListMonitorRuns,
  useListMonitors,
  useMonitorScores,
  useMonitorScoresTimeSeriesForEvaluators,
  useRerunMonitor,
  useUpdateMonitor,
} from "./monitors";

const MONITOR = { orgName: "default", projName: "shop", agentName: "bot", monitorName: "tone" };
// The monitor as runs and scores are read: by the IDs Agent Manager's monitor carries.
const READ = { orgName: "default", projName: "shop", agentId: "a-1", monitorId: "m-1" };
const SCOPE = { organization: "default", project: "shop", agentId: "a-1" };
const WINDOW = { startTime: "2026-12-01T00:00:00Z", endTime: "2026-12-02T00:00:00Z" };

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.clearAllMocks();
});

describe("monitor score hooks", () => {
  it("read a monitor's scores by its IDs, asking Agent Manager for no monitor", async () => {
    api.getMonitorScores.mockResolvedValue({ monitorId: "m-1", evaluators: [] });
    const r = await renderHook(() => useMonitorScores(READ, WINDOW));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.getMonitorScores).toHaveBeenCalledWith("m-1", WINDOW, reader);
    expect(readerFor).toHaveBeenCalledWith(SCOPE);
    expect(api.getMonitor).not.toHaveBeenCalled();
  });

  it("ask nothing without the permission to read scores", async () => {
    rendered = await renderHook(() => useMonitorScores(READ, WINDOW, { enabled: false }));
    rendered.unmount();
    rendered = await renderHook(() =>
      useMonitorScoresTimeSeriesForEvaluators(
        READ,
        { ...WINDOW, evaluators: ["Tone"] },
        { enabled: false },
      ),
    );
    rendered.unmount();
    rendered = await renderHook(() => useGroupedScores(READ, { ...WINDOW, level: "llm" }, { enabled: false }));
    expect(api.getMonitorScores).not.toHaveBeenCalled();
    expect(api.getMonitorScoresTimeSeries).not.toHaveBeenCalled();
    expect(api.getGroupedScores).not.toHaveBeenCalled();
  });

  it("ask nothing without a window, or until the page has the monitor's IDs", async () => {
    rendered = await renderHook(() => useMonitorScores(READ, {}));
    rendered.unmount();
    rendered = await renderHook(() => useMonitorScores({ ...READ, monitorId: undefined }, WINDOW));
    rendered.unmount();
    rendered = await renderHook(() => useMonitorScores({ ...READ, agentId: undefined }, WINDOW));
    expect(api.getMonitorScores).not.toHaveBeenCalled();
    expect(readerFor).not.toHaveBeenCalled();
  });

  it("send each evaluator once in the time series", async () => {
    api.getMonitorScoresTimeSeries.mockResolvedValue({ monitorId: "m-1", evaluators: [] });
    const r = await renderHook(() =>
      useMonitorScoresTimeSeriesForEvaluators(READ, { ...WINDOW, evaluators: ["Tone", "Tone", "Help"] }),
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

  it("list a monitor's runs from observability-controller by its ID", async () => {
    api.listMonitorRuns.mockResolvedValue({ runs: [], total: 0 });
    const r = await renderHook(() => useListMonitorRuns(READ, { limit: 1 }));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.listMonitorRuns).toHaveBeenCalledWith("m-1", { limit: 1 }, reader);
    expect(readerFor).toHaveBeenCalledWith(SCOPE);
    expect(api.getMonitor).not.toHaveBeenCalled();
  });

  it("read one run by the monitor's ID", async () => {
    api.getMonitorRun.mockResolvedValue({ id: "r-1", status: "success" });
    const r = await renderHook(() => useGetMonitorRun({ ...READ, runId: "r-1" }));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.getMonitorRun).toHaveBeenCalledWith("m-1", "r-1", reader);
  });

  it("read no run while none is open", async () => {
    rendered = await renderHook(() => useGetMonitorRun({ ...READ, runId: undefined }));
    expect(api.getMonitorRun).not.toHaveBeenCalled();
  });

  it("rerun a run through amp-api with the user's token", async () => {
    api.rerunMonitor.mockResolvedValue(undefined);
    const r = await renderHook(() => useRerunMonitor());
    rendered = r;
    await act(async () => {
      await r.result.current.mutateAsync({ ...MONITOR, runId: "r-1" });
    });
    expect(api.rerunMonitor).toHaveBeenCalledWith({ ...MONITOR, runId: "r-1" }, ui.getToken);
  });

  it("ask for no time series while no evaluator is named", async () => {
    const r = await renderHook(() =>
      useMonitorScoresTimeSeriesForEvaluators(READ, { ...WINDOW, evaluators: [""] }),
    );
    rendered = r;
    expect(r.result.current.fetchStatus).toBe("idle");
    expect(api.getMonitorScoresTimeSeries).not.toHaveBeenCalled();
  });

  it("turn a time range into a window for grouped scores", async () => {
    api.getGroupedScores.mockResolvedValue({ level: "agent", groups: [] });
    const r = await renderHook(() =>
      useGroupedScores(READ, { level: "agent", timeRange: TraceListTimeRange.ONE_DAY }),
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

describe("while observability-controller doesn't answer", () => {
  const noAnswer = () =>
    Object.assign(new Error("observability-controller is not reachable"), { unreachable: true });

  it("keep a run or score query quiet, as the page says it once", async () => {
    api.listMonitorRuns.mockRejectedValue(noAnswer());
    api.getMonitorScores.mockRejectedValue(
      Object.assign(new Error("down"), { status: 503, unreachable: true }),
    );
    const runs = await renderHook(() => useListMonitorRuns(READ, { limit: 3 }));
    await waitFor(() => runs.result.current.isError);
    runs.unmount();
    const r = await renderHook(() => useMonitorScores(READ, WINDOW));
    rendered = r;
    await waitFor(() => r.result.current.isError);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
  });

  it("still report any other failure", async () => {
    api.listMonitorRuns.mockRejectedValue(Object.assign(new Error("broken"), { status: 500 }));
    const r = await renderHook(() => useListMonitorRuns(READ, { limit: 3 }));
    rendered = r;
    await waitFor(() => r.result.current.isError);
    await waitFor(() => ui.pushSnackBar.mock.calls.length > 0);
    expect(ui.pushSnackBar).toHaveBeenCalledTimes(1);
  });

  it("report an Agent Manager lookup that fails before the call, not as the plane", async () => {
    reader.mockRejectedValue(Object.assign(new Error("HTTP error! status: 503"), { status: 503 }));
    api.listMonitorRuns.mockImplementation(async (_id: string, _q: unknown, using: () => unknown) =>
      using(),
    );
    const r = await renderHook(() => useListMonitorRuns(READ, { limit: 3 }));
    rendered = r;
    await waitFor(() => r.result.current.isError);
    await waitFor(() => ui.pushSnackBar.mock.calls.length > 0);
    expect(ui.pushSnackBar).toHaveBeenCalledTimes(1);
  });

  it("create and change a monitor through Agent Manager alone", async () => {
    reader.mockRejectedValue(noAnswer());
    api.createMonitor.mockResolvedValue({ id: "m-2", name: "help" });
    api.updateMonitor.mockResolvedValue({ id: "m-1", name: "tone" });
    const AGENT = { orgName: "default", projName: "shop", agentName: "bot" };
    // Alert rules and channels travel in the same calls.
    const body = {
      name: "help",
      displayName: "Help",
      type: "future" as const,
      evaluators: [{ identifier: "accuracy", displayName: "Accuracy", alertBelow: 0.8 }],
      alertChannels: ["ops-alerts"],
    };
    const change = {
      description: "Checks tone",
      evaluators: [{ identifier: "accuracy", displayName: "Accuracy" }],
      alertChannels: [],
    };
    const create = await renderHook(() => useCreateMonitor(AGENT));
    await act(async () => {
      await create.result.current.mutateAsync(body);
    });
    create.unmount();
    const update = await renderHook(() => useUpdateMonitor(MONITOR));
    rendered = update;
    await act(async () => {
      await update.result.current.mutateAsync(change);
    });
    expect(api.createMonitor).toHaveBeenCalledWith(AGENT, body, ui.getToken);
    expect(api.updateMonitor).toHaveBeenCalledWith(MONITOR, change, ui.getToken);
    expect(reader).not.toHaveBeenCalled();
    expect(api.listMonitorRuns).not.toHaveBeenCalled();
  });
});
