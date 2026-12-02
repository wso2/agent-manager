/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import type {
  FullTrace,
  ReadToken,
  TraceListResponse,
  TraceExportResponse,
  TraceFilters,
  TraceOverview,
  Span,
  TraceSpanSummary,
  TraceSpanSummaryListResponse,
} from "@agent-management-platform/types";
import type { ReadTokenSource } from "./readToken";

/** Whether the trace routes serve the trace filters; observability-query refuses them. */
export const TRACE_FILTERS_SUPPORTED = false;

/** What a trace call says when observability-query gives no answer at all. */
const QUERY_UNREACHABLE =
  "observability-query is not reachable, or doesn't allow this console's address";

/**
 * GETs path from observability-query with the source's read token, sending no
 * cookies. On a 401 it renews the token and tries once more.
 */
async function queryGET(
  path: string,
  searchParams: Record<string, string>,
  readToken: ReadTokenSource,
): Promise<Response> {
  const send = (t: ReadToken) =>
    fetch(`${t.queryUrl.replace(/\/+$/, "")}${path}?${new URLSearchParams(searchParams).toString()}`, {
      method: "GET",
      headers: { Authorization: `Bearer ${t.token}` },
      credentials: "omit",
    }).catch((cause: unknown) => {
      // A cancelled request stays an abort; any other rejection means no response came back.
      if ((cause as Error | undefined)?.name === "AbortError") throw cause;
      throw Object.assign(new Error(QUERY_UNREACHABLE), { cause });
    });
  let res = await send(await readToken());
  if (res.status === 401) res = await send(await readToken(true));
  if (!res.ok) {
    // observability-query's error body says why, as {"message": "..."}.
    const body = await res.json().catch(() => undefined);
    const message =
      typeof body?.message === "string" && body.message
        ? body.message
        : `HTTP error! status: ${res.status}`;
    throw Object.assign(new Error(message), { status: res.status, body });
  }
  return res;
}

// A trace page's paging state from the observability module.
interface ModuleTracePagination {
  limit?: number;
  total?: number;
  nextCursor?: string;
  lookedBackTo?: string;
  truncated?: boolean;
}

interface ModuleTraceList {
  traces?: TraceOverview[];
  pagination?: ModuleTracePagination;
}

interface ModuleTraceExport {
  traces?: FullTrace[];
  pagination?: ModuleTracePagination;
  spansTruncated?: boolean;
  failedTraceIds?: string[];
}

interface ModuleSpanList {
  spans?: TraceSpanSummary[];
  pagination?: { limit?: number; total?: number };
}

/** The module's trace list as the trace page reads it. */
export function toTraceList(body: ModuleTraceList): TraceListResponse {
  const traces = body.traces ?? [];
  const page = body.pagination ?? {};
  return {
    traces,
    totalCount: page.total ?? traces.length,
    lookedBackTo: page.lookedBackTo,
    truncated: page.truncated,
    nextCursor: page.nextCursor,
  };
}

/** The module's trace export as the export file holds it. */
export function toTraceExport(body: ModuleTraceExport): TraceExportResponse {
  const traces = body.traces ?? [];
  const page = body.pagination ?? {};
  return {
    traces,
    totalCount: page.total ?? traces.length,
    lookedBackTo: page.lookedBackTo,
    truncated: !!page.truncated || !!body.spansTruncated,
    spansTruncated: body.spansTruncated,
    failedTraceIds: body.failedTraceIds,
  };
}

/** The module's span list as the trace drawer reads it. */
export function toSpanList(body: ModuleSpanList): TraceSpanSummaryListResponse {
  const spans = body.spans ?? [];
  return { spans, totalCount: body.pagination?.total ?? spans.length };
}

// Params for direct observer service calls.
export interface ObserverTraceListParams {
  organization: string;
  project: string;
  component: string;
  environment: string;
  startTime: string;
  endTime: string;
  limit?: number;
  sortOrder?: 'asc' | 'desc';
  filters?: TraceFilters;
  /** Fill models on every trace; costs the server one extra upstream call per trace. */
  includeModels?: boolean;
  /** nextCursor from the previous page of the same window, sort order and filters. */
  cursor?: string;
}

/** Export takes the list's window and filters; it has no cursor or include. */
export type ExportTracesQueryParams = Omit<
  ObserverTraceListParams,
  "includeModels" | "cursor"
>;

/** Returns only the set filter fields, in a fixed order. */
export function normalizeTraceFilters(filters?: TraceFilters): TraceFilters {
  const out: TraceFilters = {};
  if (!filters) return out;
  if (filters.status) out.status = filters.status;
  if (filters.minDurationMs !== undefined) out.minDurationMs = filters.minDurationMs;
  if (filters.minTokens !== undefined) out.minTokens = filters.minTokens;
  if (filters.minSpanCount !== undefined) out.minSpanCount = filters.minSpanCount;
  if (filters.model) out.model = filters.model;
  if (filters.conversationId) out.conversationId = filters.conversationId;
  if (filters.tool) out.tool = filters.tool;
  if (filters.toolError === true) out.toolError = true;
  if (filters.mcpServer) out.mcpServer = filters.mcpServer;
  if (filters.missing?.length) out.missing = [...new Set(filters.missing)].sort();
  return out;
}

/** Query params for the set filter fields. */
export function traceFilterSearchParams(filters?: TraceFilters): Record<string, string> {
  const params: Record<string, string> = {};
  for (const [key, value] of Object.entries(normalizeTraceFilters(filters))) {
    params[key] = String(value);
  }
  return params;
}

export interface ObserverTraceSpanListParams {
  traceId: string;
  organization: string;
  project?: string;
  component?: string;
  environment?: string;
  startTime: string;
  endTime: string;
  limit?: number;
  sortOrder?: "asc" | "desc";
}

export interface ObserverTraceSpanDetailParams {
  traceId: string;
  spanId: string;
}

function assertRequired(value: string, field: string): void {
  if (!value?.trim()) throw new Error(`Missing required parameters: ${field}`);
}

/** Fetches one page of the trace list, with any filters and cursor. */
export async function getTraceList(
  params: ObserverTraceListParams,
  readToken: ReadTokenSource,
): Promise<TraceListResponse> {
  const {
    organization,
    project,
    component,
    environment,
    startTime,
    endTime,
    limit,
    sortOrder,
    filters,
    includeModels,
    cursor,
  } = params;
  assertRequired(organization, "organization");
  assertRequired(project, "project");
  assertRequired(component, "component");
  assertRequired(environment, "environment");
  assertRequired(startTime, "startTime");
  assertRequired(endTime, "endTime");

  const searchParams: Record<string, string> = {
    organization,
    project,
    agent: component,
    environment,
    startTime,
    endTime,
  };
  if (limit !== undefined) searchParams.limit = limit.toString();
  if (sortOrder) searchParams.sortOrder = sortOrder;
  Object.assign(searchParams, traceFilterSearchParams(filters));
  if (includeModels) searchParams.include = "models";
  if (cursor) searchParams.cursor = cursor;

  const res = await queryGET("/traces", searchParams, readToken);
  return toTraceList(await res.json());
}

/** Exports full traces for the window and filters. */
export async function exportTraces(
  params: ExportTracesQueryParams,
  readToken: ReadTokenSource,
): Promise<TraceExportResponse> {
  const {
    organization,
    project,
    component,
    environment,
    startTime,
    endTime,
    limit,
    sortOrder,
    filters,
  } = params;
  assertRequired(organization, "organization");
  assertRequired(project, "project");
  assertRequired(component, "component");
  assertRequired(environment, "environment");
  assertRequired(startTime, "startTime");
  assertRequired(endTime, "endTime");

  const searchParams: Record<string, string> = {
    organization,
    project,
    agent: component,
    environment,
    startTime,
    endTime,
  };
  if (limit !== undefined) searchParams.limit = limit.toString();
  if (sortOrder) searchParams.sortOrder = sortOrder;
  Object.assign(searchParams, traceFilterSearchParams(filters));

  const res = await queryGET("/traces/export", searchParams, readToken);
  return toTraceExport(await res.json());
}

export async function listTraceSpans(
  params: ObserverTraceSpanListParams,
  readToken: ReadTokenSource,
): Promise<TraceSpanSummaryListResponse> {
  const {
    traceId,
    organization,
    project,
    component,
    environment,
    startTime,
    endTime,
    limit,
    sortOrder,
  } = params;

  assertRequired(traceId, "traceId");
  assertRequired(organization, "organization");
  assertRequired(startTime, "startTime");
  assertRequired(endTime, "endTime");

  const searchParams: Record<string, string> = {
    organization,
    startTime,
    endTime,
  };
  if (project) searchParams.project = project;
  if (component) searchParams.agent = component;
  if (environment) searchParams.environment = environment;
  if (limit !== undefined) searchParams.limit = limit.toString();
  if (sortOrder) searchParams.sortOrder = sortOrder;

  const res = await queryGET(`/traces/${encodeURIComponent(traceId)}/spans`, searchParams, readToken);
  return toSpanList(await res.json());
}

export async function getSpanDetail(
  params: ObserverTraceSpanDetailParams,
  readToken: ReadTokenSource,
): Promise<Span> {
  const { traceId, spanId } = params;
  assertRequired(traceId, "traceId");
  assertRequired(spanId, "spanId");

  const res = await queryGET(
    `/traces/${encodeURIComponent(traceId)}/spans/${encodeURIComponent(spanId)}`,
    {},
    readToken,
  );
  return res.json();
}
