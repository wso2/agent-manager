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

import { type DocumentMetadata } from "./common";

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
  /** Sent only when the list asks for scores. */
  scores?: TraceScoreSummary;
}

/** The level a score was given at. */
export type ScoreLevel = "trace" | "agent" | "llm";

/** One evaluator's result: a score and explanation, or a skip reason. */
export interface ScoreValue {
  evaluatorName: string;
  level: ScoreLevel;
  score?: number;
  explanation?: string;
  skipReason?: string;
  runId: string;
  createdAt: string;
}

export interface SpanScores {
  spanId: string;
  spanLabel?: string;
  evaluators: ScoreValue[];
}

export interface TraceMonitorScores {
  monitorId: string;
  evaluators: ScoreValue[];
  spans: SpanScores[];
}

/** A trace's scores, by monitor. */
export interface TraceScoresResponse {
  traceId: string;
  monitors: TraceMonitorScores[];
}

export interface TraceEvaluation {
  monitorId: string;
  evaluatorName: string;
  level: ScoreLevel;
  mean: number | null;
  count: number;
  skippedCount: number;
}

/** A trace's scores in the list. */
export interface TraceScoreSummary {
  mean: number | null;
  count: number;
  skippedCount: number;
  evaluators: TraceEvaluation[];
}

export interface TraceListResponse {
  traces: TraceOverview[];
  totalCount: number;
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
  /** Case-insensitive substring of any entry in TraceOverview.models. */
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
  /** Only traces with a score at or above this, from 0 to 1; a skipped score never matches. */
  minScore?: number;
  /** Only traces with a score at or below this, from 0 to 1. */
  maxScore?: number;
  /** The score bounds apply to this evaluator's scores only. */
  evaluator?: string;
  /** trace compares the trace's own scores; span, any span's. */
  scoreLevel?: TraceScoreLevel;
}

/** Which scores a trace score filter compares. */
export type TraceScoreLevel = "trace" | "span";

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

/** Who sent a span: an agent, or an AI gateway through the gateway intake. */
export type SpanSource = "agent" | "gateway";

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
  /** The span's own token usage, from the span list; absent when it reports none. */
  tokenUsage?: LLMTokenUsage;
  /** Absent from servers that don't send it; treat that as "agent". */
  source?: SpanSource;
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
  /** The span's own token usage; absent when it reports none. */
  tokenUsage?: LLMTokenUsage;
  source?: SpanSource;
}

export interface TraceSpanSummaryListResponse {
  spans: TraceSpanSummary[];
  totalCount: number;
  /** Sent only when the span list asks for scores. */
  scores?: TraceScoresResponse;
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

/** Which plane serves an organization: its own or one it joined, the shared one, or none. */
export type ObservabilityPlaneKind = "own" | "shared" | "none";

/** Where agents send traces and the console reads them (GET /api/v2/observability/setup). */
export interface AgentSetup {
  /** Which plane the addresses are; with "none" there are none. */
  plane: ObservabilityPlaneKind;
  /** The OTLP/HTTP base URL, without /v1/traces. */
  otlpEndpoint?: string;
  /** observability-controller's base URL. */
  controllerUrl?: string;
  /** Where AI gateways send their spans, http(s)://host:port; absent when unset. */
  gatewayOtlpEndpoint?: string;
  /** For the shared plane only: whether its observability-controller is connected to ACP now. */
  connected?: boolean;
}

/** Whether a plane keeps the organization's traces: not with none, nor a shared one offline. */
export const planeServes = (setup: AgentSetup) =>
  setup.plane !== "none" && !(setup.plane === "shared" && setup.connected === false);

/** A connected plane's name and addresses, as an admin connects it. */
export interface ConnectObservabilityPlaneRequest {
  name: string;
  /** The collector's OTLP/HTTP base URL, as agents reach it. */
  otlpEndpoint: string;
  /** The collector's OTLP/gRPC address, http(s)://host:port, as AI gateways reach it; "" for none. */
  gatewayOtlpEndpoint: string;
  /** observability-controller's base URL, as browsers reach it. */
  controllerUrl: string;
}

/** What a connected plane said in its last health report. */
export interface ObservabilityPlaneReport {
  store: string;
  storeReachable?: boolean;
  newestSpan?: string;
  error?: "unreachable" | "timeout";
  reportedAt: string;
}

/** An organization on a connected plane. */
export interface ObservabilityPlaneOrganization {
  id: string;
  handle?: string;
  /** Whether it is the organization that connected the plane. */
  owner: boolean;
  joinedAt: string;
}

/** The plane that serves the caller's organization (GET /api/v2/observability/plane). */
export interface ObservabilityPlane {
  id: string;
  name: string;
  otlpEndpoint: string;
  /** "" when the plane takes no gateway spans. */
  gatewayOtlpEndpoint: string;
  controllerUrl: string;
  /** Whether the caller's organization connected it; else it joined it. */
  owner: boolean;
  /** Whether it serves the caller's organization now: false until it first opens its channel. */
  serving: boolean;
  /** The credential's ID, for the owner only. */
  credentialId?: string;
  connectedBy?: string;
  connectedAt: string;
  firstOpenedAt?: string;
  /** Whether its channel is open now. */
  connected: boolean;
  lastSeenAt?: string;
  report?: ObservabilityPlaneReport;
  /** The organizations on it, for the owner only. */
  organizations?: ObservabilityPlaneOrganization[];
}

/**
 * A plane as the API reads and writes it; the server sets its metadata, named by the plane's ID.
 */
export interface ObservabilityPlaneDocument {
  apiVersion: "acp.choreolabs.com/v1";
  kind: "ObservabilityPlane";
  metadata?: DocumentMetadata;
  spec: ConnectObservabilityPlaneRequest;
  status?: ObservabilityPlaneStatus;
}

/** The plane as the caller's organization sees it now. */
export type ObservabilityPlaneStatus = Pick<
  ObservabilityPlane,
  | "owner"
  | "serving"
  | "credentialId"
  | "connectedBy"
  | "firstOpenedAt"
  | "connected"
  | "lastSeenAt"
  | "report"
  | "organizations"
>;

/** A plane and its credential, which is shown this once. */
export interface ObservabilityPlaneCredential {
  plane: ObservabilityPlane;
  credential: string;
}

/** A join code, shown this once. */
export interface ObservabilityPlaneJoinCode {
  code: string;
  expiresAt: string;
}
