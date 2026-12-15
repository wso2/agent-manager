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
import { httpDELETE, httpGET, httpPATCH, httpPOST } from "../../shared/utils";
import {
  createMonitor,
  deleteMonitor,
  getGroupedScores,
  getMonitor,
  getMonitorScores,
  getMonitorScoresTimeSeries,
  listMonitorRuns,
  listMonitors,
  rerunMonitor,
  startMonitor,
  stopMonitor,
  updateMonitor,
} from "./monitors";
import { queryGET } from "./traces";
import type { TraceReader } from "./traceAccess";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPATCH: vi.fn(),
  httpDELETE: vi.fn(),
}));
vi.mock("./traces", () => ({ queryGET: vi.fn() }));

const getToken = async () => "token";
const ok = (body: unknown = {}) => new Response(JSON.stringify(body), { status: 200 });
const AGENT = { orgName: "default", projName: "shop", agentName: "my agent" };
const MONITOR = { ...AGENT, monitorName: "tone" };
const BASE = "/api/v1/observability/agents/my%20agent/monitors";
const opts = { searchParams: { project: "shop" }, token: "token" };
const reader: TraceReader = async () => ({ queryUrl: "http://q", projectId: "p", agentId: "a", token: "t" });
const WINDOW = { startTime: "2026-12-01T00:00:00Z", endTime: "2026-12-02T00:00:00Z" };

beforeEach(() => {
  for (const fn of [httpGET, httpPOST, httpPATCH, httpDELETE, queryGET]) {
    vi.mocked(fn).mockReset().mockImplementation(async () => ok());
  }
});

describe("monitor calls to amp-api", () => {
  it("list and create an agent's monitors with the project in the query", async () => {
    await listMonitors(AGENT, getToken);
    expect(httpGET).toHaveBeenCalledWith(BASE, opts);
    const body = { name: "tone", displayName: "Tone", type: "future" as const, evaluators: [] };
    await createMonitor(AGENT, body, getToken);
    expect(httpPOST).toHaveBeenCalledWith(BASE, body, opts);
  });

  it("read, change and delete one monitor", async () => {
    await getMonitor(MONITOR, getToken);
    expect(httpGET).toHaveBeenCalledWith(`${BASE}/tone`, opts);
    await updateMonitor(MONITOR, { description: "Checks tone" }, getToken);
    expect(httpPATCH).toHaveBeenCalledWith(`${BASE}/tone`, { description: "Checks tone" }, opts);
    await deleteMonitor(MONITOR, getToken);
    expect(httpDELETE).toHaveBeenCalledWith(`${BASE}/tone`, opts);
  });

  it("start, stop and rerun", async () => {
    await startMonitor(MONITOR, getToken);
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/tone/start`, {}, opts);
    await stopMonitor(MONITOR, getToken);
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/tone/stop`, {}, opts);
    await rerunMonitor({ ...MONITOR, runId: "r-1" }, getToken);
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/tone/runs/r-1/rerun`, {}, opts);
  });

  it("page the runs", async () => {
    await listMonitorRuns(MONITOR, { limit: 10, offset: 20 }, getToken);
    expect(httpGET).toHaveBeenCalledWith(`${BASE}/tone/runs`, {
      searchParams: { project: "shop", limit: "10", offset: "20" },
      token: "token",
    });
  });

  it("refuse a call with no project before sending it", async () => {
    await expect(listMonitors({ ...AGENT, projName: undefined })).rejects.toThrow("projName");
    expect(httpGET).not.toHaveBeenCalled();
  });
});

describe("monitor score calls to observability-query", () => {
  it("total the scores by the monitor's ID", async () => {
    await getMonitorScores("m-1", { ...WINDOW, evaluator: "Tone", level: "trace" }, reader);
    expect(queryGET).toHaveBeenCalledWith(
      "/monitors/m-1/scores",
      { ...WINDOW, evaluator: "Tone", level: "trace" },
      reader,
    );
  });

  it("ask for the time series of several evaluators at once", async () => {
    await getMonitorScoresTimeSeries("m-1", { ...WINDOW, evaluators: ["Tone", "Helpfulness"] }, reader);
    expect(queryGET).toHaveBeenCalledWith(
      "/monitors/m-1/scores/timeseries",
      { ...WINDOW, evaluator: "Tone,Helpfulness" },
      reader,
    );
  });

  it("break span scores down by level", async () => {
    await getGroupedScores("m-1", { ...WINDOW, level: "llm" }, reader);
    expect(queryGET).toHaveBeenCalledWith("/monitors/m-1/scores/breakdown", { ...WINDOW, level: "llm" }, reader);
  });
});
