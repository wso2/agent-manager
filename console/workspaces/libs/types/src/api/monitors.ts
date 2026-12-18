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

import { type AgentPathParams, type DocumentMetadata, type PaginationMeta } from "./common";

export type EvaluationLevel = "trace" | "agent" | "llm";
/** A chart point: one trace, or the traces that start in a minute, an hour, a day or a week. */
export type MonitorScoreGranularity = "trace" | "minute" | "hour" | "day" | "week";

export type MonitorType = "future" | "past";
export type MonitorStatus = "Active" | "Suspended" | "Failed" | "Unknown";
export type MonitorRunStatus = "pending" | "running" | "success" | "failed";

export interface MonitorEvaluator {
  /** The evaluator's fixed name in the monitor, its scores' key; the server makes it if unset. */
  name?: string;
  identifier: string;
  displayName: string;
  config?: Record<string, unknown>;
  /** The alert rule: a run whose mean is under it alerts. Above 0 and at most 1. */
  alertBelow?: number;
}

export interface MonitorRunResponse {
  id: string;
  monitorName?: string;
  evaluators: MonitorEvaluator[];
  traceStart: string;
  traceEnd: string;
  startedAt?: string;
  completedAt?: string;
  status: MonitorRunStatus;
  errorMessage?: string;
  scores?: EvaluatorScoreSummary[];
}

export interface MonitorResponse {
  id: string;
  name: string;
  displayName: string;
  description?: string;
  type: MonitorType;
  projectName: string;
  agentName: string;
  agentId: string;
  evaluators: MonitorEvaluator[];
  intervalMinutes?: number;
  traceStart?: string;
  traceEnd?: string;
  samplingRate: number;
  /** The notification channels, by handle, the monitor's alerts go to. */
  alertChannels: string[];
  status: MonitorStatus;
  latestRun?: MonitorLatestRun;
  /** When a started future monitor runs next. */
  nextRunTime?: string;
  createdAt: string;
}

/** The last ended run observability-controller reported to Agent Manager, with its totals. */
export interface MonitorLatestRun {
  id: string;
  traceStart: string;
  traceEnd: string;
  startedAt?: string;
  completedAt: string;
  status: "success" | "failed";
  errorMessage?: string;
  scores: EvaluatorScoreSummary[];
}

export interface MonitorListResponse {
  monitors: MonitorResponse[];
  total: number;
}

/** A monitor as the API reads and writes it. */
export interface MonitorDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "Monitor";
  /** name is the monitor's handle; annotations name its project and agent. */
  metadata: DocumentMetadata;
  spec: MonitorSpec;
  status?: MonitorDocumentStatus;
}

/** What a monitor runs; on update an optional field left out keeps its value. */
export interface MonitorSpec {
  displayName: string;
  description?: string;
  type: MonitorType;
  evaluators: MonitorEvaluator[];
  intervalMinutes?: number;
  traceStart?: string;
  traceEnd?: string;
  samplingRate?: number;
  alertChannels?: string[];
}

/** What the server sets on a monitor. */
export interface MonitorDocumentStatus {
  state: MonitorStatus;
  agentId: string;
  latestRun?: MonitorLatestRun;
  nextRunTime?: string;
}

export interface MonitorDocumentList {
  count: number;
  list: MonitorDocument[];
  pagination: PaginationMeta;
}

export interface MonitorRunListResponse {
  runs: MonitorRunResponse[];
  total: number;
}

export interface CreateMonitorRequest {
  name: string;
  displayName: string;
  description?: string;
  evaluators: MonitorEvaluator[];
  type: MonitorType;
  intervalMinutes?: number;
  traceStart?: string;
  traceEnd?: string;
  samplingRate?: number;
  alertChannels?: string[];
}

export interface UpdateMonitorRequest {
  displayName?: string;
  description?: string;
  evaluators?: MonitorEvaluator[];
  intervalMinutes?: number;
  traceStart?: string;
  traceEnd?: string;
  samplingRate?: number;
  /** Replaces the monitor's notification channels; an empty list removes them. */
  alertChannels?: string[];
}

export type ListMonitorsPathParams = AgentPathParams;
export type CreateMonitorPathParams = AgentPathParams;

export interface MonitorPathParams extends AgentPathParams {
  monitorName: string | undefined;
}

export type GetMonitorPathParams = MonitorPathParams;
export type UpdateMonitorPathParams = MonitorPathParams;
export type DeleteMonitorPathParams = MonitorPathParams;
export type StopMonitorPathParams = MonitorPathParams;
export type StartMonitorPathParams = MonitorPathParams;

export interface RerunMonitorPathParams extends MonitorPathParams {
  runId: string | undefined;
}

/**
 * A monitor whose runs and scores observability-controller serves, by the IDs Agent Manager
 * gives.
 */
export interface MonitorReadParams {
  orgName: string;
  projName: string;
  /** The monitor's agentId. */
  agentId: string | undefined;
  /** The monitor's id. */
  monitorId: string | undefined;
}

/** One run of such a monitor. */
export interface MonitorRunReadParams extends MonitorReadParams {
  runId: string | undefined;
}

export interface ListMonitorRunsQueryParams {
  limit?: number;
  offset?: number;
}

export interface MonitorScoresQueryParams {
  startTime?: string;
  endTime?: string;
  evaluator?: string;
  level?: EvaluationLevel;
}

export interface MonitorScoresTimeSeriesQueryParams {
  startTime?: string;
  endTime?: string;
  evaluators: string[];
}

export interface TimeRange {
  start: string;
  end: string;
}

export interface EvaluatorScoreSummary {
  evaluatorName: string;
  level: EvaluationLevel;
  count: number;
  skippedCount: number;
  failedCount?: number;
  aggregations: Record<string, unknown>;
}

export interface MonitorScoresResponse {
  monitorId: string;
  timeRange: TimeRange;
  evaluators: EvaluatorScoreSummary[];
}

export interface TimeSeriesPoint {
  timestamp: string;
  /** The trace's, at trace granularity only. */
  traceId?: string;
  count: number;
  skippedCount: number;
  aggregations: Record<string, unknown>;
}

export interface BatchTimeSeriesEvaluatorSeries {
  evaluatorName: string;
  points: TimeSeriesPoint[];
}

export interface BatchTimeSeriesResponse {
  monitorId: string;
  granularity: MonitorScoreGranularity;
  timeRange: TimeRange;
  evaluators: BatchTimeSeriesEvaluatorSeries[];
  truncated?: boolean;
}

export interface LabelEvaluatorSummary {
  evaluatorName: string;
  mean: number | null;
  count: number;
  skippedCount: number;
}

export interface ScoreLabelGroup {
  label: string;
  evaluators: LabelEvaluatorSummary[];
}

/** Span scores break down by agent or by model. */
export type BreakdownLevel = "agent" | "llm";

export interface GroupedScoresResponse {
  monitorId: string;
  level: BreakdownLevel;
  timeRange: TimeRange;
  groups: ScoreLabelGroup[];
}

export interface GroupedScoresQueryParams {
  startTime?: string;
  endTime?: string;
  level: BreakdownLevel;
}

/** The address and model LLM judges call; the key is never returned. */
export interface JudgeConnectionResponse {
  baseUrl: string;
  model: string;
  /** The header the key is sent in; api-key unless set. */
  apiKeyHeader: string;
  hasApiKey: boolean;
  updatedBy: string;
  updatedAt: string;
}

/** Sets the judge connection; without apiKey the stored key is kept. */
export interface JudgeConnectionRequest {
  baseUrl: string;
  model: string;
  /** The header the key is sent in; left out, api-key. */
  apiKeyHeader?: string;
  apiKey?: string;
}

/**
 * The organization's only judge connection as the API reads and writes it; the key is never
 * returned.
 */
export interface JudgeConnectionDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "JudgeConnection";
  metadata?: DocumentMetadata;
  spec: JudgeConnectionRequest;
  status?: { hasApiKey: boolean; updatedBy: string; updateTimestamp: string };
}
