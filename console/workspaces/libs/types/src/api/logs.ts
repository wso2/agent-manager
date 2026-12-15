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

import { type AgentPathParams } from "./common";
import { type TraceListTimeRange } from "./traces";

// Common Log Types
export type LogLevel = "DEBUG" | "INFO" | "WARN" | "ERROR";

// Runtime Logs Request - supports either timeRange OR custom startTime/endTime
export interface LogFilterRequest {
  environmentName: string;
  // Either provide timeRange (will be calculated) OR startTime/endTime (fixed time)
  timeRange?: TraceListTimeRange;
  startTime?: string; // RFC3339 format (required if timeRange not provided)
  endTime?: string; // RFC3339 format (required if timeRange not provided)
  limit?: number; // 1-10000
  sortOrder?: "asc" | "desc";
  logLevels?: LogLevel[];
  searchPhrase?: string;
}

// Runtime Logs Response
export interface LogEntry {
  timestamp: string; // ISO date-time
  log: string;
  logLevel: LogLevel;
}

export interface LogsResponse {
  logs: LogEntry[];
  totalCount: number;
  tookMs: number;
}

export type FilterAgentRuntimeLogsPathParams = AgentPathParams;
