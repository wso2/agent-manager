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

import { useCallback } from "react";
import { keepPreviousData, useQueryClient, type QueryKey } from "@tanstack/react-query";
import {
  cancelShadowScan,
  clearShadowScans,
  createShadowConnection,
  createShadowRunnerScan,
  createShadowScan,
  deleteShadowConnection,
  deleteShadowFinding,
  deleteShadowFindings,
  deleteShadowScan,
  downloadShadowInventoryTemplate,
  getShadowConnection,
  getShadowFinding,
  getShadowScan,
  getShadowSummary,
  listShadowConnections,
  listShadowFindings,
  listShadowProviders,
  listShadowScans,
  listUnmanagedShadowFindings,
  onboardShadowFinding,
  testShadowConnection,
  updateShadowConnection,
  uploadShadowInventory,
  uploadShadowScanResults,
} from "../apis/shadow-ai-discovery";
import type {
  ShadowAgentSummary,
  ShadowConnectionListResponse,
  ShadowConnectionRequest,
  ShadowConnectionResponse,
  ShadowConnectionTest,
  ShadowFindingDetail,
  ShadowFindingListQuery,
  ShadowFindingListResponse,
  ShadowFindingSummary,
  ShadowInventoryFormat,
  ShadowInventoryUploadResponse,
  ShadowOnboardingRequest,
  ShadowProviderListResponse,
  ShadowFindingClearResponse,
  ShadowRunnerScanRequest,
  ShadowRunnerScanResponse,
  ShadowScanClearResponse,
  ShadowScanListQuery,
  ShadowScanListResponse,
  ShadowScanRequest,
  ShadowScanResponse,
  ShadowScanResults,
  ShadowScanResultsUploadResponse,
  ShadowScanStatus,
} from "@agent-management-platform/types";
import { useAuthHooks } from "@agent-management-platform/auth";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { isNotFoundError } from "../../shared/utils";

/** The module's id; its hooks stay idle while the server has it off. */
const SHADOW_MODULE = "shadow-ai-discovery";

/** How often an active scan is polled. */
export const SHADOW_SCAN_POLL_MS = 3000;

/** Whether a scan is still queued or running. */
export function isShadowScanActive(status: ShadowScanStatus | undefined): boolean {
  return status === "queued" || status === "running";
}

/** Hook to read the platform catalog: forms, permissions and evidence definitions. */
export function useShadowProviders(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowProviderListResponse>({
    queryKey: ["shadow-ai-discovery", "providers", orgName],
    queryFn: () => listShadowProviders(getToken),
    enabled: present && !!orgName,
    staleTime: Infinity,
  });
}

/** Hook to read finding counts and the latest scan; polls while a scan runs. */
export function useShadowSummary(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowAgentSummary>({
    queryKey: ["shadow-ai-discovery", "summary", orgName],
    queryFn: () => getShadowSummary(getToken),
    enabled: present && !!orgName,
    refetchInterval: (q) =>
      isShadowScanActive(q.state.data?.latestScan?.status) ? SHADOW_SCAN_POLL_MS : false,
  });
}

export function useShadowConnections(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowConnectionListResponse>({
    queryKey: ["shadow-ai-discovery", "connections", orgName],
    queryFn: () => listShadowConnections(getToken),
    enabled: present && !!orgName,
  });
}

export function useShadowConnection(orgName: string | undefined, connectionId: string | undefined) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowConnectionResponse>({
    queryKey: ["shadow-ai-discovery", "connections", orgName, connectionId],
    queryFn: () => getShadowConnection(connectionId ?? "", getToken),
    enabled: present && !!orgName && !!connectionId,
  });
}

/**
 * Hook to list one page of scans; polls while one on the page is active. A
 * newer scan waiting for results can sit above the running one, so every scan
 * is checked. Without a limit, the server's default page.
 */
export function useShadowScans(orgName: string | undefined, query: ShadowScanListQuery = {}) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  const { limit, offset } = query;
  return useApiQuery<ShadowScanListResponse>({
    queryKey: ["shadow-ai-discovery", "scans", orgName, { limit, offset }],
    queryFn: () => listShadowScans(getToken, { limit, offset }),
    enabled: present && !!orgName,
    // Another page keeps the rows on screen until it arrives (not another org's).
    placeholderData: (prev, prevQuery) =>
      prevQuery?.queryKey[2] === orgName ? keepPreviousData(prev) : undefined,
    refetchInterval: (q) =>
      q.state.data?.scans?.some((s) => isShadowScanActive(s.status)) ? SHADOW_SCAN_POLL_MS : false,
  });
}

/** Hook to read one scan; polls while it is queued or running, for its progress. */
export function useShadowScan(orgName: string | undefined, scanId: string | undefined) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowScanResponse>({
    queryKey: ["shadow-ai-discovery", "scans", orgName, scanId],
    queryFn: () => getShadowScan(scanId ?? "", getToken),
    enabled: present && !!orgName && !!scanId,
    refetchInterval: (q) =>
      isShadowScanActive(q.state.data?.status) ? SHADOW_SCAN_POLL_MS : false,
  });
}

export function useShadowFindings(orgName: string | undefined, query: ShadowFindingListQuery) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowFindingListResponse>({
    queryKey: ["shadow-ai-discovery", "findings", orgName, query],
    queryFn: () => listShadowFindings(query, getToken),
    enabled: present && !!orgName,
  });
}

/** Every unmanaged agent, for the Catalog's Unmanaged tab. */
export function useUnmanagedShadowFindings(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowFindingSummary[]>({
    queryKey: ["shadow-ai-discovery", "findings", orgName, "unmanaged"],
    queryFn: () => listUnmanagedShadowFindings(getToken),
    enabled: present && !!orgName,
  });
}

export function useShadowFinding(orgName: string | undefined, findingId: string | undefined) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent(SHADOW_MODULE);
  return useApiQuery<ShadowFindingDetail>({
    queryKey: ["shadow-ai-discovery", "findings", orgName, "one", findingId],
    queryFn: () => getShadowFinding(findingId ?? "", getToken),
    enabled: present && !!orgName && !!findingId,
  });
}

/** Invalidates everything a Shadow Agent Discovery change can affect. */
function useInvalidateShadow() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["shadow-ai-discovery"] });
}

/**
 * Refreshes the agents lists and the summary. A running scan's page calls it as
 * each connector finishes, since only the scan itself is polled.
 */
export function useRefreshShadowFindings(orgName: string | undefined) {
  const queryClient = useQueryClient();
  return useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["shadow-ai-discovery", "findings", orgName] });
    void queryClient.invalidateQueries({ queryKey: ["shadow-ai-discovery", "summary", orgName] });
  }, [queryClient, orgName]);
}

/** Refreshes the sources list, for a caller whose view of it turned out to be stale. */
export function useRefreshShadowConnections(orgName: string | undefined) {
  const queryClient = useQueryClient();
  return useCallback(
    () => queryClient.invalidateQueries({ queryKey: ["shadow-ai-discovery", "connections", orgName] }),
    [queryClient, orgName],
  );
}

/**
 * Creates a source. With `silent`, no success or error notice is shown: the caller
 * reports the outcome itself.
 */
export function useCreateShadowConnection(
  orgName: string | undefined,
  options?: { silent?: boolean },
) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowConnectionResponse, unknown, ShadowConnectionRequest>({
    // "platform" keeps the telemetry operation name (create:platform); the notice says Source.
    action: { verb: "create", target: "platform" },
    successMessage: () => "Source created successfully",
    showSuccess: !options?.silent,
    showError: !options?.silent,
    mutationFn: (body) => createShadowConnection(body, getToken),
    onSuccess: () => invalidate(),
  });
}

export function useUpdateShadowConnection(
  orgName: string | undefined,
  connectionId: string | undefined,
) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowConnectionResponse, unknown, ShadowConnectionRequest>({
    // "platform" keeps the telemetry operation name (update:platform); the notice says Source.
    action: { verb: "update", target: "platform" },
    successMessage: () => "Source updated successfully",
    mutationFn: (body) => updateShadowConnection(connectionId ?? "", body, getToken),
    onSuccess: () => invalidate(),
  });
}

export function useDeleteShadowConnection(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  const invalidate = useInvalidateShadow();
  return useApiMutation<void, unknown, string>({
    // "platform" keeps the telemetry operation name (delete:platform); the notice says Source.
    action: { verb: "delete", target: "platform" },
    successMessage: () => "Source deleted successfully",
    mutationFn: (connectionId) => deleteShadowConnection(connectionId, getToken),
    onSuccess: (_data, connectionId) => {
      // Drop the row at once: the refetch below can take a moment, and a row
      // still on screen could be deleted again (404).
      queryClient.setQueryData<ShadowConnectionListResponse>(
        ["shadow-ai-discovery", "connections", orgName],
        (old) =>
          old && { ...old, connections: old.connections.filter((c) => c.id !== connectionId) },
      );
      return invalidate();
    },
  });
}

export function useTestShadowConnection() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowConnectionTest, unknown, string>({
    showSuccess: false,
    mutationFn: (connectionId) => testShadowConnection(connectionId, getToken),
    onSuccess: () => invalidate(),
  });
}

export function useStartShadowScan() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowScanResponse, unknown, ShadowScanRequest>({
    action: { verb: "start", target: "scan" },
    mutationFn: (body) => createShadowScan(body, getToken),
    onSuccess: () => invalidate(),
  });
}

/**
 * Generate command: creates a pending source code scan for a GitHub
 * connection, and returns the scanner image the command runs.
 */
export function useCreateShadowRunnerScan() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<
    ShadowRunnerScanResponse,
    unknown,
    { connectionId: string } & ShadowRunnerScanRequest
  >({
    // The panel or dialog shows the command and the error itself.
    showSuccess: false,
    showError: false,
    mutationFn: ({ connectionId, ...body }) =>
      createShadowRunnerScan(connectionId, body, getToken),
    // The new pending scan shows in Scans.
    onSuccess: () => invalidate(),
  });
}

/**
 * Uploads a results file's results to the scan waiting for them. The dialog
 * shows errors itself; the success notice names the agents found.
 */
export function useUploadShadowScanResults() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<
    ShadowScanResultsUploadResponse,
    unknown,
    { scanId: string; results: ShadowScanResults }
  >({
    showError: false,
    successMessage: (r) =>
      `Results uploaded: ${r.findingsCount} ${r.findingsCount === 1 ? "agent" : "agents"} found`,
    // The variables hold the whole results file: drop them from the cache at once.
    gcTime: 0,
    mutationFn: ({ scanId, results }) =>
      uploadShadowScanResults(scanId, results, getToken),
    // The scan, its agents and the summary change; a 409 means the scan
    // changed meanwhile: refresh it either way.
    onSettled: () => invalidate(),
  });
}

/**
 * Uploads an inventory file to a Bring your own inventory connection. The
 * panel shows the result and the error itself.
 */
export function useUploadShadowInventory(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    ShadowInventoryUploadResponse,
    unknown,
    { connectionId: string; file: File }
  >({
    showSuccess: false,
    showError: false,
    // The variables hold the whole file: drop them from the cache at once.
    gcTime: 0,
    mutationFn: ({ connectionId, file }) =>
      uploadShadowInventory(connectionId, file, getToken),
    onSuccess: () =>
      Promise.all(
        ["connections", "scans", "findings", "summary"].map((k) =>
          queryClient.invalidateQueries({ queryKey: ["shadow-ai-discovery", k, orgName] }),
        ),
      ),
  });
}

/** Downloads the inventory template in a format; the error shows as a notice. */
export function useDownloadShadowInventoryTemplate() {
  const { getToken } = useAuthHooks();
  return useApiMutation<void, unknown, ShadowInventoryFormat>({
    showSuccess: false,
    errorMessage: () => "The template could not be downloaded. Try again.",
    mutationFn: (format) => downloadShadowInventoryTemplate(format, getToken),
  });
}

/**
 * Cancels a scan that is waiting for results, queued or running. The agents
 * already found stay; unfinished connections are not scanned.
 */
export function useCancelShadowScan() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<void, unknown, string>({
    successMessage: () => "Scan cancelled",
    errorMessage: (e) =>
      (e as { status?: number })?.status === 409
        ? "The scan has already finished."
        : "The scan could not be cancelled. Try again.",
    mutationFn: (scanId) => cancelShadowScan(scanId, getToken),
    // Refreshes the summary, the scans and the scan detail. A 409 means the
    // scan finished meanwhile: refresh it either way.
    onSettled: () => invalidate(),
  });
}

/** Whether a query is of one scan: the scan itself, or the agents it found. */
function isQueryOfScan(key: QueryKey, orgName: string | undefined, scanId: string): boolean {
  if (key[0] !== "shadow-ai-discovery" || key[2] !== orgName) return false;
  if (key[1] === "scans") return key[3] === scanId;
  return key[1] === "findings" && (key[3] as { scanId?: string } | undefined)?.scanId === scanId;
}

/**
 * Deletes one finished scan, with its call results and its list of agents.
 * The agents found and their evidence are kept.
 */
export function useDeleteShadowScan(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, string>({
    successMessage: () => "Scan deleted",
    errorMessage: (e) => {
      const status = (e as { status?: number })?.status;
      if (status === 409) return "The scan has not finished. Cancel it first.";
      if (status === 404) return "The scan was already deleted.";
      return "The scan could not be deleted. Try again.";
    },
    mutationFn: (scanId) => deleteShadowScan(scanId, getToken),
    // Refreshes what Clear scans refreshes. Once the scan is gone, its own page and
    // agents are left out: they would only fetch a 404 while that page goes back.
    onSettled: (_data, error, scanId) => {
      const gone = !error || (error as { status?: number })?.status === 404;
      return queryClient.invalidateQueries({
        queryKey: ["shadow-ai-discovery"],
        predicate: (q) => !gone || !isQueryOfScan(q.queryKey, orgName, scanId),
      });
    },
  });
}

/** Deletes the finished scans. Findings are not changed. */
export function useClearShadowScans() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowScanClearResponse, unknown, void>({
    successMessage: (r) => (r.deleted === 1 ? "1 scan cleared" : `${r.deleted} scans cleared`),
    mutationFn: () => clearShadowScans(getToken),
    onSuccess: () => invalidate(),
  });
}

/**
 * Links the agent to the agent registered or created for it. `silent` leaves
 * the success and error notices to the caller.
 */
export function useOnboardShadowFinding(
  orgName: string | undefined,
  findingId: string | undefined,
  { silent = false }: { silent?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowFindingDetail, unknown, ShadowOnboardingRequest>({
    showSuccess: !silent,
    showError: !silent,
    successMessage: () => "Agent onboarded",
    mutationFn: (body) => onboardShadowFinding(findingId ?? "", body, getToken),
    onSuccess: () => invalidate(),
  });
}

/** Deletes an agent, on every connection that found it. */
export function useDeleteShadowFinding() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, string>({
    action: { verb: "delete", target: "agent" },
    mutationFn: async (findingId) => {
      // An agent another admin already deleted counts as deleted.
      try {
        await deleteShadowFinding(findingId, getToken);
      } catch (e) {
        if (!isNotFoundError(e)) throw e;
      }
    },
    // Refresh everything but the deleted agent's own page, which would only fail with 404
    // while it goes back to the list. After an error, refresh it too.
    onSettled: (_data, error, findingId) =>
      queryClient.invalidateQueries({
        queryKey: ["shadow-ai-discovery"],
        predicate: (q) => !!error || !isQueryOfFinding(q.queryKey, findingId),
      }),
  });
}

/** Whether a query is useShadowFinding's query of this agent. */
function isQueryOfFinding(key: QueryKey, findingId: string): boolean {
  return key[1] === "findings" && key[3] === "one" && key[4] === findingId;
}

/** Deletes every agent of the organization. Platforms and scans are kept. */
export function useDeleteShadowFindings() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowFindingClearResponse, unknown, void>({
    successMessage: (r) => (r.deleted === 1 ? "1 agent deleted" : `${r.deleted} agents deleted`),
    mutationFn: () => deleteShadowFindings(getToken),
    onSuccess: () => invalidate(),
  });
}
