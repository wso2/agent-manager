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

import { useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import  {
  type CreateMonitorPathParams,
  type CreateMonitorRequest,
  type DeleteMonitorPathParams,
  type EvaluationLevel,
  type GetMonitorPathParams,
  type GetMonitorRunPathParams,
  type GroupedScoresPathParams,
  type GroupedScoresResponse,
  type ListMonitorRunsPathParams,
  type ListMonitorRunsQueryParams,
  type ListMonitorsPathParams,
  type MonitorListResponse,
  type MonitorPathParams,
  type MonitorResponse,
  type MonitorRunListResponse,
  type MonitorRunResponse,
  type MonitorScoresPathParams,
  type MonitorScoresQueryParams,
  type MonitorScoresResponse,
  type MonitorScoresTimeSeriesPathParams,
  type MonitorScoresTimeSeriesQueryParams,
  type RerunMonitorPathParams,
  type StartMonitorPathParams,
  type StopMonitorPathParams,
  type BatchTimeSeriesResponse,
  type UpdateMonitorPathParams,
  type UpdateMonitorRequest,
  type TraceListTimeRange,
  getTimeRange,
} from "@agent-management-platform/types";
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
} from "../apis/monitors";
import { useTraceReaders } from "./traceAccess";

/** Whether every part of a monitor's address is set. */
function hasMonitor(params: MonitorPathParams): boolean {
  return !!params.orgName && !!params.projName && !!params.agentName && !!params.monitorName;
}

/** Finds a monitor's ID and a reader of its agent's runs and scores in observability-query. */
function useMonitorSource() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  const readerFor = useTraceReaders();
  return async ({ orgName, projName, agentName, monitorName }: MonitorPathParams) => {
    // The same query as useGetMonitor, to share its cache.
    const params = { orgName, projName, agentName, monitorName };
    const monitor = await queryClient.fetchQuery({
      queryKey: ["monitor", params],
      queryFn: () => getMonitor(params, getToken),
    });
    const reader = readerFor({
      organization: orgName ?? "",
      project: projName ?? "",
      agent: agentName ?? "",
    });
    return { monitorId: monitor.id, reader };
  };
}

export function useListMonitors(params: ListMonitorsPathParams) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent("ai-observability");
  return useApiQuery<MonitorListResponse>({
    queryKey: ["monitors", params],
    queryFn: () => listMonitors(params, getToken),
    enabled: present && !!params.orgName && !!params.projName && !!params.agentName,
  });
}

export function useGetMonitor(params: GetMonitorPathParams) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent("ai-observability");
  return useApiQuery<MonitorResponse>({
    queryKey: ["monitor", params],
    queryFn: () => getMonitor(params, getToken),
    enabled: present && hasMonitor(params),
  });
}

export function useCreateMonitor(params: CreateMonitorPathParams) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<MonitorResponse, unknown, CreateMonitorRequest>({
    action: { verb: 'create', target: 'monitor' },
    mutationFn: (body) => createMonitor(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["monitors"] });
    },
  });
}

export function useUpdateMonitor(params: UpdateMonitorPathParams) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<MonitorResponse, unknown, UpdateMonitorRequest>({
    action: { verb: 'update', target: 'monitor' },
    mutationFn: (body) => updateMonitor(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["monitors"] });
      queryClient.invalidateQueries({ queryKey: ["monitor"] });
    },
  });
}

export function useDeleteMonitor() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteMonitorPathParams>({
    action: { verb: 'delete', target: 'monitor' },
    mutationFn: (mutationParams) => deleteMonitor(mutationParams, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["monitors"] });
    },
  });
}

export function useStopMonitor() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<MonitorResponse, unknown, StopMonitorPathParams>({
    action: { verb: 'stop', target: 'monitor' },
    mutationFn: async (mutationParams) => {
      const response = await stopMonitor(mutationParams, getToken);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["monitors"] }),
        queryClient.invalidateQueries({ queryKey: ["monitor"] }),
      ]);
      return response;
    },
  });
}

export function useStartMonitor() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<MonitorResponse, unknown, StartMonitorPathParams>({
    action: { verb: 'start', target: 'monitor' },
    mutationFn: async (mutationParams) => {
      const response = await startMonitor(mutationParams, getToken);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["monitors"] }),
        queryClient.invalidateQueries({ queryKey: ["monitor"] }),
      ]);
      return response;
    },
  });
}

export function useListMonitorRuns(
  params: ListMonitorRunsPathParams,
  queryParams?: ListMonitorRunsQueryParams
) {
  const present = useUIModulePresent("ai-observability");
  const source = useMonitorSource();
  return useApiQuery<MonitorRunListResponse>({
    queryKey: ["monitor-runs", params, queryParams],
    queryFn: async () => {
      const { monitorId, reader } = await source(params);
      return listMonitorRuns(monitorId, queryParams, reader);
    },
    refetchInterval: 30000,
    enabled: present && hasMonitor(params),
  });
}

export function useGetMonitorRun(params: GetMonitorRunPathParams) {
  const present = useUIModulePresent("ai-observability");
  const source = useMonitorSource();
  return useApiQuery<MonitorRunResponse>({
    queryKey: ["monitor-runs", params],
    queryFn: async () => {
      const { monitorId, reader } = await source(params);
      return getMonitorRun(monitorId, params.runId ?? "", reader);
    },
    refetchInterval: 30000,
    enabled: present && hasMonitor(params) && !!params.runId,
  });
}

export function useRerunMonitor() {
  const queryClient = useQueryClient();
  const source = useMonitorSource();
  return useApiMutation<MonitorRunResponse, unknown, RerunMonitorPathParams>({
    action: { verb: 'rerun', target: 'monitor' },
    mutationFn: async (params) => {
      const { monitorId, reader } = await source(params);
      return rerunMonitor(monitorId, params.runId ?? "", reader);
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["monitor-runs"] });
    },
  });
}

export function useMonitorScores(
  params: MonitorScoresPathParams,
  query: MonitorScoresQueryParams & { timeRange?: TraceListTimeRange },
  options?: { enabled?: boolean },
) {
  const present = useUIModulePresent("ai-observability");
  const source = useMonitorSource();
  return useApiQuery<MonitorScoresResponse>({
    queryKey: ["monitor-scores", params, query],
    queryFn: async () => {
      const { timeRange, ...rest } = query;
      let finalQuery: MonitorScoresQueryParams = rest;
      if (timeRange) {
        const { startTime, endTime } = getTimeRange(timeRange);
        finalQuery = { ...finalQuery, startTime, endTime };
      }
      const { monitorId, reader } = await source(params);
      return getMonitorScores(monitorId, finalQuery, reader);
    },
    refetchInterval: 30000,
    enabled:
      present &&
      (options?.enabled ?? true) &&
      hasMonitor(params) &&
      (!!query.timeRange || (!!query.startTime && !!query.endTime)),
  });
}

type MultiEvaluatorTimeSeriesQuery = {
  startTime?: string;
  endTime?: string;
  evaluators: string[];
  timeRange?: TraceListTimeRange;
};

export function useMonitorScoresTimeSeriesForEvaluators(
  params: MonitorScoresTimeSeriesPathParams,
  query: MultiEvaluatorTimeSeriesQuery,
  options?: { enabled?: boolean },
) {
  const present = useUIModulePresent("ai-observability");
  const source = useMonitorSource();
  return useApiQuery<BatchTimeSeriesResponse>({
    queryKey: ["monitor-scores-timeseries-batch", params, query],
    queryFn: async () => {
      const { evaluators, timeRange, ...rest } = query;
      const { monitorId, reader } = await source(params);
      const uniqueEvaluators = Array.from(new Set(evaluators)).filter(Boolean);
      if (uniqueEvaluators.length === 0) {
        return { monitorId, granularity: "trace", evaluators: [] };
      }
      let baseQuery: MonitorScoresTimeSeriesQueryParams = {
        ...rest,
        evaluators: uniqueEvaluators,
      };
      if (timeRange) {
        const { startTime, endTime } = getTimeRange(timeRange);
        baseQuery = { ...baseQuery, startTime, endTime };
      }
      return getMonitorScoresTimeSeries(monitorId, baseQuery, reader);
    },
    refetchInterval: 30000,
    enabled:
      present &&
      (options?.enabled ?? true) &&
      hasMonitor(params) &&
      Array.isArray(query.evaluators) &&
      query.evaluators.length > 0 &&
      (!!query.timeRange || (!!query.startTime && !!query.endTime)),
  });
}

export function useGroupedScores(
  params: GroupedScoresPathParams,
  query: {
    level: EvaluationLevel;
    timeRange?: TraceListTimeRange;
    startTime?: string;
    endTime?: string;
  },
  options?: { enabled?: boolean },
) {
  const present = useUIModulePresent("ai-observability");
  const source = useMonitorSource();
  return useApiQuery<GroupedScoresResponse>({
    queryKey: ["grouped-scores", params, query],
    queryFn: async () => {
      const { timeRange, ...rest } = query;
      let finalQuery = rest as { level: EvaluationLevel; startTime?: string; endTime?: string };
      if (timeRange) {
        const { startTime, endTime } = getTimeRange(timeRange);
        finalQuery = { ...finalQuery, startTime, endTime };
      }
      const { monitorId, reader } = await source(params);
      return getGroupedScores(monitorId, finalQuery, reader);
    },
    refetchInterval: 30000,
    enabled:
      present &&
      (options?.enabled ?? true) &&
      hasMonitor(params) &&
      (!!query.timeRange || (!!query.startTime && !!query.endTime)),
  });
}
