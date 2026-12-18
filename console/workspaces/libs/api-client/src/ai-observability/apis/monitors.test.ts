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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import {
  createMonitor,
  deleteMonitor,
  getGroupedScores,
  getMonitor,
  getMonitorRun,
  getMonitorScores,
  getMonitorScoresTimeSeries,
  listMonitorRuns,
  listMonitors,
  rerunMonitor,
  startMonitor,
  stopMonitor,
  updateMonitor,
} from "./monitors";
import { controllerGET } from "./traces";
import type { TraceReader } from "./traceAccess";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));
vi.mock("./traces", () => ({ controllerGET: vi.fn() }));

const getToken = async () => "token";
const ok = (body: unknown = {}) => new Response(JSON.stringify(body), { status: 200 });
const AGENT = { orgName: "default", projName: "shop", agentName: "my agent" };
const MONITOR = { ...AGENT, monitorName: "tone" };
const BASE = "/api/v1/observability/agents/my%20agent/monitors";
const opts = { searchParams: { project: "shop" }, token: "token" };
const reader: TraceReader = async () => ({ queryUrl: "http://q", projectId: "p", agentId: "a", token: "t" });
const WINDOW = { startTime: "2026-12-01T00:00:00Z", endTime: "2026-12-02T00:00:00Z" };

// A monitor, a page of them and a page of runs, as the APIs answer them.
const ANNOTATIONS = {
  "ai-control-plane.choreolabs.com/project-id": "shop",
  "ai-control-plane.choreolabs.com/agent": "my agent",
};
const DOC = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Monitor",
  metadata: { name: "tone", uid: "m-1", annotations: ANNOTATIONS },
  spec: { displayName: "Tone", type: "future", evaluators: [] },
  status: { state: "Active", agentId: "a" },
};
const PAGE = { count: 0, list: [], pagination: { limit: 100, offset: 0, total: 0 } };

beforeEach(() => {
  for (const fn of [httpPOST, httpPUT, httpDELETE]) {
    vi.mocked(fn).mockReset().mockImplementation(async () => ok(DOC));
  }
  vi.mocked(httpGET).mockReset().mockImplementation(async (url) => ok(url === BASE ? PAGE : DOC));
  vi.mocked(controllerGET).mockReset().mockImplementation(async () => ok(PAGE));
});

describe("monitor calls to amp-api", () => {
  it("list and create an agent's monitors with the project in the query", async () => {
    await listMonitors(AGENT, getToken);
    expect(httpGET).toHaveBeenCalledWith(BASE, {
      searchParams: { project: "shop", limit: "100", offset: "0" },
      token: "token",
    });
    const body = { name: "tone", displayName: "Tone", type: "future" as const, evaluators: [] };
    await createMonitor(AGENT, body, getToken);
    expect(httpPOST).toHaveBeenCalledWith(
      BASE,
      {
        apiVersion: DOC.apiVersion,
        kind: "Monitor",
        metadata: { name: "tone", annotations: ANNOTATIONS },
        spec: { displayName: "Tone", type: "future", evaluators: [] },
      },
      opts,
    );
  });

  it("read, change and delete one monitor", async () => {
    await getMonitor(MONITOR, getToken);
    expect(httpGET).toHaveBeenCalledWith(`${BASE}/tone`, opts);
    await updateMonitor(MONITOR, { description: "Checks tone" }, getToken);
    expect(httpPUT).toHaveBeenCalledWith(
      `${BASE}/tone`,
      expect.objectContaining({ kind: "Monitor", spec: expect.objectContaining({ description: "Checks tone", type: "future" }) }),
      opts,
    );
    await deleteMonitor(MONITOR, getToken);
    expect(httpDELETE).toHaveBeenCalledWith(`${BASE}/tone`, opts);
  });

  it("start and stop", async () => {
    await startMonitor(MONITOR, getToken);
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/tone/start`, {}, opts);
    await stopMonitor(MONITOR, getToken);
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/tone/stop`, {}, opts);
  });

  it("rerun a run with a POST and read no body", async () => {
    vi.mocked(httpPOST).mockResolvedValueOnce(new Response(null, { status: 202 }));
    await expect(rerunMonitor({ ...MONITOR, runId: "r 1" }, getToken)).resolves.toBeUndefined();
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/tone/runs/r%201/rerun`, {}, opts);
  });

  it("refuse a rerun that names no run before sending it", async () => {
    await expect(rerunMonitor({ ...MONITOR, runId: "" }, getToken)).rejects.toThrow("runId");
    expect(httpPOST).not.toHaveBeenCalled();
  });

  it("refuse a call with no project before sending it", async () => {
    await expect(listMonitors({ ...AGENT, projName: undefined })).rejects.toThrow("projName");
    expect(httpGET).not.toHaveBeenCalled();
  });
});

describe("run calls to observability-controller", () => {
  it("page the runs by the monitor's ID", async () => {
    await listMonitorRuns("m-1", { limit: 10, offset: 20 }, reader);
    expect(controllerGET).toHaveBeenCalledWith("/monitors/m-1/runs", { limit: "10", offset: "20" }, reader);
    await listMonitorRuns("m-1", undefined, reader);
    expect(controllerGET).toHaveBeenLastCalledWith("/monitors/m-1/runs", {}, reader);
  });

  it("read one run", async () => {
    await getMonitorRun("m-1", "r 1", reader);
    expect(controllerGET).toHaveBeenCalledWith("/monitors/m-1/runs/r%201", {}, reader);
  });

  it("call nothing on amp-api, and refuse a run with no ID", async () => {
    await expect(getMonitorRun("m-1", "", reader)).rejects.toThrow("runId");
    expect(controllerGET).not.toHaveBeenCalled();
    expect(httpGET).not.toHaveBeenCalled();
    expect(httpPOST).not.toHaveBeenCalled();
  });
});

describe("monitor score calls to observability-controller", () => {
  it("total the scores by the monitor's ID", async () => {
    await getMonitorScores("m-1", { ...WINDOW, evaluator: "Tone", level: "trace" }, reader);
    expect(controllerGET).toHaveBeenCalledWith(
      "/monitors/m-1/scores",
      { ...WINDOW, evaluator: "Tone", level: "trace" },
      reader,
    );
  });

  it("ask for the time series of several evaluators at once, leaving the granularity to the server", async () => {
    await getMonitorScoresTimeSeries("m-1", { ...WINDOW, evaluators: ["Tone", "Helpfulness"] }, reader);
    expect(controllerGET).toHaveBeenCalledWith(
      "/monitors/m-1/scores/timeseries",
      { ...WINDOW, evaluator: ["Tone", "Helpfulness"] },
      reader,
    );
    expect(vi.mocked(controllerGET).mock.lastCall?.[1]).not.toHaveProperty("granularity");
  });

  it("give the time series by minute as the server sends it", async () => {
    const series = {
      monitorId: "m-1",
      granularity: "minute",
      timeRange: { start: WINDOW.startTime, end: WINDOW.endTime },
      evaluators: [{ evaluatorName: "Tone", points: [{ timestamp: "2026-12-01T10:05:00Z", count: 20, skippedCount: 2, aggregations: { mean: 0.5 } }] }],
    };
    vi.mocked(controllerGET).mockResolvedValue(ok(series));
    await expect(getMonitorScoresTimeSeries("m-1", { ...WINDOW, evaluators: ["Tone"] }, reader)).resolves.toEqual(series);
  });

  it("read the time series unfiltered when a name has a comma, which the server would split", async () => {
    await getMonitorScoresTimeSeries("m-1", { ...WINDOW, evaluators: ["Tone, formal", "Help"] }, reader);
    expect(controllerGET).toHaveBeenCalledWith("/monitors/m-1/scores/timeseries", WINDOW, reader);
  });

  it("break span scores down by level", async () => {
    await getGroupedScores("m-1", { ...WINDOW, level: "llm" }, reader);
    expect(controllerGET).toHaveBeenCalledWith("/monitors/m-1/scores/breakdown", { ...WINDOW, level: "llm" }, reader);
  });
});

describe("a monitor observability-controller has no copy of yet", () => {
  const notFound = () =>
    Object.assign(new Error("The agent has no such span, monitor or run"), { status: 404 });
  const window = { start: WINDOW.startTime, end: WINDOW.endTime };

  it("has no runs and no scores yet", async () => {
    vi.mocked(controllerGET).mockRejectedValue(notFound());
    await expect(listMonitorRuns("m-1", { limit: 3 }, reader)).resolves.toEqual({ runs: [], total: 0 });
    await expect(getMonitorScores("m-1", WINDOW, reader)).resolves.toEqual({
      monitorId: "m-1",
      timeRange: window,
      evaluators: [],
    });
    await expect(
      getMonitorScoresTimeSeries("m-1", { ...WINDOW, evaluators: ["Tone"] }, reader),
    ).resolves.toEqual({ monitorId: "m-1", granularity: "trace", timeRange: window, evaluators: [] });
    await expect(getGroupedScores("m-1", { ...WINDOW, level: "agent" }, reader)).resolves.toEqual({
      monitorId: "m-1",
      level: "agent",
      timeRange: window,
      groups: [],
    });
  });

  it("still fails on a missing run, and on any other error", async () => {
    vi.mocked(controllerGET).mockRejectedValue(notFound());
    await expect(getMonitorRun("m-1", "r-1", reader)).rejects.toMatchObject({ status: 404 });
    const broken = Object.assign(new Error("boom"), { status: 500 });
    vi.mocked(controllerGET).mockRejectedValue(broken);
    await expect(listMonitorRuns("m-1", undefined, reader)).rejects.toBe(broken);
    await expect(getMonitorScores("m-1", WINDOW, reader)).rejects.toBe(broken);
  });
});
