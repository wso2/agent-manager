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

import {
  AMP_AGENT_ANNOTATION,
  agentAnnotations,
  projectOf,
  type BatchTimeSeriesResponse,
  type CreateMonitorPathParams,
  type CreateMonitorRequest,
  type DeleteMonitorPathParams,
  type GetMonitorPathParams,
  type GroupedScoresQueryParams,
  type GroupedScoresResponse,
  type ListMonitorRunsQueryParams,
  type ListMonitorsPathParams,
  type MonitorDocument,
  type MonitorDocumentList,
  type MonitorListResponse,
  type MonitorResponse,
  type MonitorRunListResponse,
  type MonitorRunResponse,
  type MonitorScoresQueryParams,
  type MonitorScoresResponse,
  type MonitorScoresTimeSeriesQueryParams,
  type MonitorSpec,
  type RerunMonitorPathParams,
  type StartMonitorPathParams,
  type StopMonitorPathParams,
  type TimeRange,
  type UpdateMonitorPathParams,
  type UpdateMonitorRequest,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  nullIfNotFound,
  SERVICE_BASE,
} from "../../shared/utils";
import { controllerGET } from "./traces";
import type { TraceReader } from "./traceAccess";

/** An agent's monitors in the observability module, and the project query they need. */
function monitorsPath(params: ListMonitorsPathParams, suffix = ""): string {
  const agent = encodeRequired(params.agentName, "agentName");
  return `${SERVICE_BASE}/observability/agents/${agent}/monitors${suffix}`;
}

function projectQuery(params: ListMonitorsPathParams): Record<string, string> {
  if (!params.projName) throw new Error("Missing required parameter: projName");
  return { project: params.projName };
}

function monitorPath(params: GetMonitorPathParams, suffix = ""): string {
  return monitorsPath(params, `/${encodeRequired(params.monitorName, "monitorName")}${suffix}`);
}

const API_VERSION = "ai-control-plane.choreolabs.com/v1";

/** The most monitors one list page holds. */
const MONITOR_PAGE = 100;

/** A monitor document of the agent in params. */
function monitorDocument(
  params: ListMonitorsPathParams,
  name: string,
  spec: MonitorSpec,
): MonitorDocument {
  if (!params.agentName) throw new Error("Missing required parameter: agentName");
  const annotations = agentAnnotations(projectQuery(params).project, params.agentName);
  return { apiVersion: API_VERSION, kind: "Monitor", metadata: { name, annotations }, spec };
}

/** The monitor a document holds, as the console shows it. */
export function monitorFromDocument(doc: MonitorDocument): MonitorResponse {
  const { metadata, spec, status } = doc;
  return {
    id: metadata.uid ?? "",
    name: metadata.name,
    displayName: spec.displayName,
    description: spec.description,
    type: spec.type,
    projectName: projectOf(metadata),
    agentName: metadata.annotations?.[AMP_AGENT_ANNOTATION] ?? "",
    agentId: status?.agentId ?? "",
    evaluators: spec.evaluators,
    intervalMinutes: spec.intervalMinutes,
    traceStart: spec.traceStart,
    traceEnd: spec.traceEnd,
    samplingRate: spec.samplingRate ?? 1,
    alertChannels: spec.alertChannels ?? [],
    status: status?.state ?? "Unknown",
    latestRun: status?.latestRun,
    nextRunTime: status?.nextRunTime,
    createdAt: metadata.creationTimestamp ?? "",
  };
}

/** Every monitor of the agent, read a page at a time. */
export async function listMonitors(
  params: ListMonitorsPathParams,
  getToken?: () => Promise<string>
): Promise<MonitorListResponse> {
  const token = getToken ? await getToken() : undefined;
  const monitors: MonitorResponse[] = [];
  for (let offset = 0; ; offset += MONITOR_PAGE) {
    const searchParams = {
      ...projectQuery(params),
      limit: String(MONITOR_PAGE),
      offset: String(offset),
    };
    const res = await httpGET(monitorsPath(params), { searchParams, token });
    const page: MonitorDocumentList = await res.json();
    monitors.push(...page.list.map(monitorFromDocument));
    if (page.list.length === 0 || offset + page.list.length >= page.pagination.total) {
      return { monitors, total: page.pagination.total };
    }
  }
}

export async function createMonitor(
  params: CreateMonitorPathParams,
  body: CreateMonitorRequest,
  getToken?: () => Promise<string>
): Promise<MonitorResponse> {
  const searchParams = projectQuery(params);
  const token = getToken ? await getToken() : undefined;
  const { name, ...spec } = body;
  const doc = monitorDocument(params, name, spec);
  const res = await httpPOST(monitorsPath(params), doc, { searchParams, token });
  return monitorFromDocument(await res.json());
}

export async function getMonitor(
  params: GetMonitorPathParams,
  getToken?: () => Promise<string>
): Promise<MonitorResponse> {
  const searchParams = projectQuery(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(monitorPath(params), { searchParams, token });
  return monitorFromDocument(await res.json());
}

/** Changes the monitor: the fields body leaves out keep their saved values. */
export async function updateMonitor(
  params: UpdateMonitorPathParams,
  body: UpdateMonitorRequest,
  getToken?: () => Promise<string>
): Promise<MonitorResponse> {
  const searchParams = projectQuery(params);
  const token = getToken ? await getToken() : undefined;
  const current = await httpGET(monitorPath(params), { searchParams, token });
  const saved: MonitorDocument = await current.json();
  const spec: MonitorSpec = {
    ...body,
    displayName: body.displayName ?? saved.spec.displayName,
    type: saved.spec.type,
    evaluators: body.evaluators ?? saved.spec.evaluators,
  };
  const doc = monitorDocument(params, saved.metadata.name, spec);
  const res = await httpPUT(monitorPath(params), doc, { searchParams, token });
  return monitorFromDocument(await res.json());
}

export async function deleteMonitor(
  params: DeleteMonitorPathParams,
  getToken?: () => Promise<string>
): Promise<void> {
  const searchParams = projectQuery(params);
  const token = getToken ? await getToken() : undefined;
  await httpDELETE(monitorPath(params), { searchParams, token });
}

export async function stopMonitor(
  params: StopMonitorPathParams,
  getToken?: () => Promise<string>
): Promise<MonitorResponse> {
  const searchParams = projectQuery(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(monitorPath(params, "/stop"), {}, { searchParams, token });
  return monitorFromDocument(await res.json());
}

export async function startMonitor(
  params: StartMonitorPathParams,
  getToken?: () => Promise<string>
): Promise<MonitorResponse> {
  const searchParams = projectQuery(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(monitorPath(params, "/start"), {}, { searchParams, token });
  return monitorFromDocument(await res.json());
}

/** A monitor's run path in observability-controller, by the monitor's ID. */
function runsPath(monitorId: string, suffix = ""): string {
  return `/monitors/${encodeRequired(monitorId, "monitorId")}/runs${suffix}`;
}

// observability-controller answers 404 for a monitor whose copy from Agent Manager hasn't arrived
// yet, so the run list and the scores read that as nothing yet.

/** The window an empty score answer reports. */
function windowOf(query: { startTime?: string; endTime?: string }): TimeRange {
  return { start: query.startTime ?? "", end: query.endTime ?? "" };
}

/** A page of the monitor's runs, newest first, from observability-controller. */
export async function listMonitorRuns(
  monitorId: string,
  queryParams: ListMonitorRunsQueryParams | undefined,
  reader: TraceReader,
): Promise<MonitorRunListResponse> {
  const searchParams: Record<string, string> = {};
  if (queryParams?.limit != null) {
    searchParams.limit = String(queryParams.limit);
  }
  if (queryParams?.offset != null) {
    searchParams.offset = String(queryParams.offset);
  }
  const res = await nullIfNotFound(controllerGET(runsPath(monitorId), searchParams, reader));
  if (!res) return { runs: [], total: 0 };
  const page: { list: MonitorRunResponse[]; pagination: { total: number } } = await res.json();
  return { runs: page.list, total: page.pagination.total };
}

/** One run of the monitor, from observability-controller. */
export async function getMonitorRun(
  monitorId: string,
  runId: string,
  reader: TraceReader,
): Promise<MonitorRunResponse> {
  const res = await controllerGET(runsPath(monitorId, `/${encodeRequired(runId, "runId")}`), {}, reader);
  return res.json();
}

/** Asks Agent Manager for a new run over the window of runId. */
export async function rerunMonitor(
  params: RerunMonitorPathParams,
  getToken?: () => Promise<string>
): Promise<void> {
  const searchParams = projectQuery(params);
  const token = getToken ? await getToken() : undefined;
  const run = encodeRequired(params.runId, "runId");
  await httpPOST(monitorPath(params, `/runs/${run}/rerun`), {}, { searchParams, token });
}

/** A monitor's score path in observability-controller, by the monitor's ID. */
function scoresPath(monitorId: string, suffix = ""): string {
  return `/monitors/${encodeRequired(monitorId, "monitorId")}/scores${suffix}`;
}

/** Each evaluator's totals over the window, from observability-controller. */
export async function getMonitorScores(
  monitorId: string,
  query: MonitorScoresQueryParams,
  reader: TraceReader,
): Promise<MonitorScoresResponse> {
  const searchParams: Record<string, string> = {
    startTime: query.startTime ?? "",
    endTime: query.endTime ?? "",
  };
  if (query.evaluator) searchParams.evaluator = query.evaluator;
  if (query.level) searchParams.level = query.level;
  const res = await nullIfNotFound(controllerGET(scoresPath(monitorId), searchParams, reader));
  return res ? res.json() : { monitorId, timeRange: windowOf(query), evaluators: [] };
}

/** Each named evaluator's points over the window, from observability-controller. */
export async function getMonitorScoresTimeSeries(
  monitorId: string,
  query: MonitorScoresTimeSeriesQueryParams,
  reader: TraceReader,
): Promise<BatchTimeSeriesResponse> {
  const searchParams: Record<string, string | string[]> = {
    startTime: query.startTime ?? "",
    endTime: query.endTime ?? "",
  };
  // observability-controller splits every evaluator value at commas, so a name with one is read
  // unfiltered: the answer then holds every evaluator with points.
  if (!query.evaluators.some((name) => name.includes(","))) {
    searchParams.evaluator = query.evaluators;
  }
  const res = await nullIfNotFound(
    controllerGET(scoresPath(monitorId, "/timeseries"), searchParams, reader),
  );
  return res
    ? res.json()
    : { monitorId, granularity: "trace", timeRange: windowOf(query), evaluators: [] };
}

/** Agent or LLM span scores by span label, from observability-controller. */
export async function getGroupedScores(
  monitorId: string,
  query: GroupedScoresQueryParams,
  reader: TraceReader,
): Promise<GroupedScoresResponse> {
  const searchParams: Record<string, string> = {
    startTime: query.startTime ?? "",
    endTime: query.endTime ?? "",
    level: query.level,
  };
  const res = await nullIfNotFound(
    controllerGET(scoresPath(monitorId, "/breakdown"), searchParams, reader),
  );
  return res
    ? res.json()
    : { monitorId, level: query.level, timeRange: windowOf(query), groups: [] };
}
