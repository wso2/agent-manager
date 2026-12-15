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

import { afterEach, describe, expect, it, vi } from "vitest";
import { renderHook, waitFor, type RenderedHook } from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({ getToken: async () => "tok" }));
const reader = vi.hoisted(() => vi.fn());
const api = vi.hoisted(() => ({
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
  useGroupedScores,
  useMonitorScores,
  useMonitorScoresTimeSeriesForEvaluators,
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
