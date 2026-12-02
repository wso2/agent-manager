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

export interface TokenUsage {
  inputTokens: number;
  outputTokens: number;
  totalTokens: number;
  /**
   * True when the trace had more LLM leaf spans than the trace-list view
   * aggregates, so the totals are a sum of only the first N leaves. The UI
   * should render with a "+" / "approximate" marker.
   */
  partial?: boolean;
}

export interface TraceStatus {
  errorCount: number;
}

export interface TraceScore {
  score?: number | null;
  totalCount: number;
  skippedCount: number;
}

export interface TraceOverview {
  traceId: string;
  rootSpanId: string;
  rootSpanName: string;
  rootSpanKind?: string;
  startTime: string;
  endTime: string;
  durationInNanos: number;
  spanCount: number;
  tokenUsage?: TokenUsage;
  status?: TraceStatus;
  input?: string;
  output?: string;
  models?: string[];
  conversationId?: string;
  tools?: string[];
  failedTools?: string[];
  mcpServers?: string[];
  score?: TraceScore | null;
}

export interface TraceListResponse {
  traces: TraceOverview[];
  totalCount: number;
  /** How far back the server looked (RFC3339Nano). Display only, never a paging bound. */
  lookedBackTo?: string;
  /** True when a server cap stopped the request before the page filled. */
  truncated?: boolean;
  /** Opaque cursor for the next page of the same window; absent when the window ran out. */
  nextCursor?: string;
}

/** A trace field the missing filter can require to be absent. */
export type TraceMissingField = 'conversationId';

/** Server-side trace list filters. Set fields AND together. */
export interface TraceFilters {
  status?: 'error' | 'ok';
  minDurationMs?: number;
  minTokens?: number;
  minSpanCount?: number;
  /** Case-insensitive substring of any entry in TraceOverview.models. Implies includeModels. */
  model?: string;
  conversationId?: string;
  /** Case-insensitive substring of any entry in TraceOverview.tools. */
  tool?: string;
  /** Only traces with a failed tool; with tool set, the failed tool must be one tool matches. */
  toolError?: boolean;
  /** Case-insensitive substring of any entry in TraceOverview.mcpServers. */
  mcpServer?: string;
  /** Only traces without these fields. Can't be combined with the same field's value filter. */
  missing?: TraceMissingField[];
}

// Keep Trace as an alias for backward compatibility
export type Trace = TraceOverview;

export interface SpanStatus {
  error: boolean;
  errorType?: string;
  message?: string;
}

export interface LLMTokenUsage {
  inputTokens: number;
  outputTokens: number;
  cacheReadInputTokens?: number;
  totalTokens: number;
}

export interface ToolCall {
  id: string;
  name: string;
  arguments: string;
}

export interface PromptMessage {
  role: "system" | "user" | "assistant" | "tool" | "unknown";
  content?: string;
  toolCalls?: ToolCall[];
}

export interface ToolDefinition {
  name: string;
  description?: string;
  parameters?: string;
}

export interface LLMData {
  tools?: ToolDefinition[];
  model?: string;
  vendor?: string;
  temperature?: number;
  tokenUsage?: LLMTokenUsage;
}

export interface ToolData {
  name?: string;
}

export interface EmbeddingData {
  model?: string;
  vendor?: string;
  tokenUsage?: LLMTokenUsage;
}

export interface RetrieverData {
  vectorDB?: string;
  collection?: string;
  topK?: number;
}

export interface AgentData {
  name?: string;
  tools?: string[];
  model?: string;
  framework?: string;
  systemPrompt?: string;
  tokenUsage?: LLMTokenUsage;
}

export interface CrewAITaskData {
  name?: string;
  description?: string;
  tools?: ToolDefinition[];
}

export interface AmpAttributes {
  kind: string;
  input?: PromptMessage[] | string[] | string;
  output?: PromptMessage[] | string;
  status?: SpanStatus;
  data?: LLMData | ToolData | EmbeddingData | RetrieverData | AgentData | CrewAITaskData;
}

export interface Span {
  traceId?: string;
  spanId: string;
  parentSpanId?: string;
  name: string;
  service?: string;
  startTime: string;
  endTime?: string;
  durationInNanos: number;
  kind?: string;
  status?: string;
  statusMessage?: string;
  attributes?: Record<string, unknown>;
  resource?: Record<string, unknown>;
  ampAttributes?: AmpAttributes;
}

/** Lightweight span row from GET /api/v1/traces/{traceId}/spans (no attributes). */
export interface TraceSpanSummary {
  spanId: string;
  spanName: string;
  spanKind?: string;
  parentSpanId?: string;
  startTime: string;
  endTime: string;
  durationNs: number;
  error?: boolean;
  statusMessage?: string;
}

export interface TraceSpanSummaryListResponse {
  spans: TraceSpanSummary[];
  totalCount: number;
}

export interface GetTracePathParams {
  orgName: string | undefined;
  projName: string | undefined;
  agentName: string | undefined;
  traceId: string | undefined;
  environment?: string;
}

export type GetTraceListPathParams = { 
  orgName: string | undefined,
  projName: string | undefined,
  agentName: string | undefined,
  environment?: string,
  startTime?: string,
  endTime?: string,
  limit?: number,
  offset?: number,
  sortOrder?: 'asc' | 'desc',
};

export const TraceListTimeRange = {
  TEN_MINUTES: '10m',
  THIRTY_MINUTES: '30m',
  ONE_HOUR: '1h',
  THREE_HOURS: '3h',
  SIX_HOURS: '6h',
  TWELVE_HOURS: '12h',
  ONE_DAY: '1d',
  THREE_DAYS: '3d',
  SEVEN_DAYS: '7d',
  THIRTY_DAYS: '30d',
} as const;
export type TraceListTimeRange = typeof TraceListTimeRange[keyof typeof TraceListTimeRange];

export interface FullTrace {
  traceId: string;
  rootSpanName: string;
  startTime: string;
  endTime: string;
  durationInNanos: number;
  spans: Span[];
  tokenUsage?: TokenUsage;
  status?: TraceStatus;
  input?: string;
  output?: string;
}

export interface TraceExportResponse {
  traces: FullTrace[];
  totalCount: number;
  /** How far a filtered export looked (RFC3339Nano); absent without filters. */
  lookedBackTo?: string;
  /** True when the search stopped before the end of the time range or spansTruncated is true. */
  truncated?: boolean;
  /** True when an exported trace hit the 10,000 span cap and its spans were cut. */
  spansTruncated?: boolean;
  /** Traces left out of the file because they couldn't be read. */
  failedTraceIds?: string[];
}

export type ExportTracesPathParams = {
  orgName: string | undefined;
  projName: string | undefined;
  agentName: string | undefined;
  environment?: string;
  startTime?: string;
  endTime?: string;
  limit?: number;
  offset?: number;
  sortOrder?: 'asc' | 'desc';
};

/** Where agents send traces and the console reads them (GET /m/observability/setup). */
export interface AgentSetup {
  /** The OTLP/HTTP base URL, without /v1/traces. */
  otlpEndpoint: string;
  /** observability-query's base URL, read with read tokens. */
  queryUrl: string;
}

/**
 * A read token for one agent's traces, and observability-query's URL to use
 * it at (POST /m/observability/read-token).
 */
export interface ReadToken {
  token: string;
  /** RFC 3339. */
  expiresAt: string;
  queryUrl: string;
}
