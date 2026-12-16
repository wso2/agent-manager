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

import { fetchWithBackendToken } from "@agent-management-platform/auth";
import type {
  FullTrace,
  TraceListResponse,
  TraceExportResponse,
  TraceFilters,
  TraceOverview,
  Span,
  TraceScoresResponse,
  TraceSpanSummary,
  TraceSpanSummaryListResponse,
} from "@agent-management-platform/types";
import type { TraceReader } from "./traceAccess";

/** What a trace call says when observability-query gives no answer at all. */
const QUERY_UNREACHABLE =
  "observability-query is not reachable, or doesn't allow this console's address";

/** Gateway statuses: observability-query, or a proxy in front of it, could not serve. */
const UNAVAILABLE = new Set([502, 503, 504]);

/**
 * Whether observability-query itself didn't answer: no response came back, or a 502, 503
 * or 504. A failed Agent Manager lookup before the call is not this.
 */
export function isQueryUnreachable(error: unknown): boolean {
  return (error as { unreachable?: unknown } | null | undefined)?.unreachable === true;
}

/** GETs path from observability-query with the user token and no cookies. */
export function queryGET(
  path: string,
  searchParams: Record<string, string | string[]>,
  reader: TraceReader,
): Promise<Response> {
  return queryCall("GET", path, searchParams, reader);
}

/** POSTs to path in observability-query with no body, the user token and no cookies. */
export function queryPOST(
  path: string,
  searchParams: Record<string, string | string[]>,
  reader: TraceReader,
): Promise<Response> {
  return queryCall("POST", path, searchParams, reader);
}

async function queryCall(
  method: "GET" | "POST",
  path: string,
  searchParams: Record<string, string | string[]>,
  reader: TraceReader,
): Promise<Response> {
  const { queryUrl, projectId, agentId, token } = await reader();
  const query = new URLSearchParams({ projectId, agentId });
  // A list sends its key once per value.
  for (const [key, value] of Object.entries(searchParams)) {
    for (const item of Array.isArray(value) ? value : [value]) query.append(key, item);
  }
  const res = await fetchWithBackendToken(`${queryUrl.replace(/\/+$/, "")}${path}?${query.toString()}`, {
    method,
    headers: token ? { Authorization: `Bearer ${token}` } : {},
    credentials: "omit",
  }).catch((cause: unknown) => {
    // A cancelled request stays an abort; any other rejection means no response came back.
    if ((cause as Error | undefined)?.name === "AbortError") throw cause;
    throw Object.assign(new Error(QUERY_UNREACHABLE), { cause, unreachable: true });
  });
  if (!res.ok) {
    // observability-query's error body says why, as {"message": "..."}.
    const body = await res.json().catch(() => undefined);
    const message =
      typeof body?.message === "string" && body.message
        ? body.message
        : `HTTP error! status: ${res.status}`;
    throw Object.assign(new Error(message), {
      status: res.status,
      body,
      unreachable: UNAVAILABLE.has(res.status),
    });
  }
  return res;
}

// A trace page's paging state from the observability module.
interface ModuleTracePagination {
  limit?: number;
  total?: number;
  nextCursor?: string;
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
  scores?: TraceScoresResponse;
}

/** The module's trace list as the trace page reads it. */
export function toTraceList(body: ModuleTraceList): TraceListResponse {
  const traces = body.traces ?? [];
  const page = body.pagination ?? {};
  return {
    traces,
    totalCount: page.total ?? traces.length,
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
    spansTruncated: body.spansTruncated,
    failedTraceIds: body.failedTraceIds,
  };
}

/** The module's span list as the trace drawer reads it. */
export function toSpanList(body: ModuleSpanList): TraceSpanSummaryListResponse {
  const spans = body.spans ?? [];
  const list: TraceSpanSummaryListResponse = {
    spans,
    totalCount: body.pagination?.total ?? spans.length,
  };
  if (body.scores) list.scores = body.scores;
  return list;
}

// Params for direct observer service calls.
export interface ObserverTraceListParams {
  startTime: string;
  endTime: string;
  limit?: number;
  sortOrder?: 'asc' | 'desc';
  filters?: TraceFilters;
  /** nextCursor from the previous page of the same window, sort order and filters. */
  cursor?: string;
  /** Sends each trace's scores, which needs the permission to read scores. */
  includeScores?: boolean;
}

/** Export takes the list's window and filters; it has no cursor. */
export type ExportTracesQueryParams = Omit<ObserverTraceListParams, "cursor" | "includeScores">;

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
  if (filters.minScore !== undefined) out.minScore = filters.minScore;
  if (filters.maxScore !== undefined) out.maxScore = filters.maxScore;
  if (filters.evaluator) out.evaluator = filters.evaluator;
  if (filters.scoreLevel) out.scoreLevel = filters.scoreLevel;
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
  startTime: string;
  endTime: string;
  limit?: number;
  sortOrder?: "asc" | "desc";
  /** Sends the trace's scores with the spans. */
  includeScores?: boolean;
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
  reader: TraceReader,
): Promise<TraceListResponse> {
  const {
    startTime,
    endTime,
    limit,
    sortOrder,
    filters,
    cursor,
    includeScores,
  } = params;
  assertRequired(startTime, "startTime");
  assertRequired(endTime, "endTime");

  const searchParams: Record<string, string> = {
    startTime,
    endTime,
  };
  if (limit !== undefined) searchParams.limit = limit.toString();
  if (sortOrder) searchParams.sortOrder = sortOrder;
  Object.assign(searchParams, traceFilterSearchParams(filters));
  if (cursor) searchParams.cursor = cursor;
  if (includeScores) searchParams.includeScores = "true";

  const res = await queryGET("/traces", searchParams, reader);
  return toTraceList(await res.json());
}

/** Exports full traces for the window and filters. */
export async function exportTraces(
  params: ExportTracesQueryParams,
  reader: TraceReader,
): Promise<TraceExportResponse> {
  const {
    startTime,
    endTime,
    limit,
    sortOrder,
    filters,
  } = params;
  assertRequired(startTime, "startTime");
  assertRequired(endTime, "endTime");

  const searchParams: Record<string, string> = {
    startTime,
    endTime,
  };
  if (limit !== undefined) searchParams.limit = limit.toString();
  if (sortOrder) searchParams.sortOrder = sortOrder;
  Object.assign(searchParams, traceFilterSearchParams(filters));

  const res = await queryGET("/traces/export", searchParams, reader);
  return toTraceExport(await res.json());
}

export async function listTraceSpans(
  params: ObserverTraceSpanListParams,
  reader: TraceReader,
): Promise<TraceSpanSummaryListResponse> {
  const {
    traceId,
    startTime,
    endTime,
    limit,
    sortOrder,
    includeScores,
  } = params;

  assertRequired(traceId, "traceId");
  assertRequired(startTime, "startTime");
  assertRequired(endTime, "endTime");

  const searchParams: Record<string, string> = {
    startTime,
    endTime,
  };
  if (limit !== undefined) searchParams.limit = limit.toString();
  if (sortOrder) searchParams.sortOrder = sortOrder;
  if (includeScores) searchParams.includeScores = "true";

  const res = await queryGET(`/traces/${encodeURIComponent(traceId)}/spans`, searchParams, reader);
  return toSpanList(await res.json());
}

export async function getSpanDetail(
  params: ObserverTraceSpanDetailParams,
  reader: TraceReader,
): Promise<Span> {
  const { traceId, spanId } = params;
  assertRequired(traceId, "traceId");
  assertRequired(spanId, "spanId");

  const res = await queryGET(
    `/traces/${encodeURIComponent(traceId)}/spans/${encodeURIComponent(spanId)}`,
    {},
    reader,
  );
  return res.json();
}
