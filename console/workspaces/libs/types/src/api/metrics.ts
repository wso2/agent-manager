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

// Metrics Request
export interface MetricsFilterRequest {
  environmentName: string;
  startTime?: string; // RFC3339 format
  endTime?: string; // RFC3339 format
}

// Metrics Response
export interface MetricDataPoint {
  time: string; // RFC3339 format
  value: number; // CPU as decimal cores, memory as bytes
}

export interface MetricsResponse {
  cpuUsage: MetricDataPoint[];
  cpuRequests: MetricDataPoint[];
  cpuLimits: MetricDataPoint[];
  memory: MetricDataPoint[];
  memoryRequests: MetricDataPoint[];
  memoryLimits: MetricDataPoint[];
}

// Path/Query helpers
export type GetAgentMetricsPathParams = AgentPathParams;

// Re-export log types for convenience
export type {
  LogFilterRequest,
  LogEntry,
  LogsResponse,
  FilterAgentRuntimeLogsPathParams,
} from "./logs";
