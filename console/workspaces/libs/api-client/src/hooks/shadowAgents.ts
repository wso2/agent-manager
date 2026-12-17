/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
  onboardShadowFinding,
  testShadowConnection,
  testShadowConnectionDraft,
  updateShadowConnection,
  uploadShadowInventory,
  uploadShadowScanResults,
} from "../apis";
import type {
  ShadowAgentSummary,
  ShadowConnectionListResponse,
  ShadowConnectionRequest,
  ShadowConnectionResponse,
  ShadowConnectionTest,
  ShadowConnectionTestRequest,
  ShadowFindingDetail,
  ShadowFindingListQuery,
  ShadowFindingListResponse,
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
import { isNotFoundError } from "../utils";
import { useApiMutation, useApiQuery } from "./react-query-notifications";
import { useRuntimeConfig } from "./runtime-config";

/**
 * Whether the deployment runs Shadow Agent Discovery and the Agent Registry.
 * The service decides, through GET /api/v1/config (SHADOW_AGENTS_ENABLED);
 * the console has no flag of its own. Absent, or while the config has not
 * loaded, is false.
 */
export function useShadowAgentsEnabled(): boolean {
  const { data } = useRuntimeConfig();
  return data?.shadowAgentsEnabled === true;
}

/** How often an active scan is polled. */
export const SHADOW_SCAN_POLL_MS = 3000;

/** Whether a scan is still queued or running. */
export function isShadowScanActive(status: ShadowScanStatus | undefined): boolean {
  return status === "queued" || status === "running";
}

/** Hook to read the platform catalog: forms, permissions and evidence definitions. */
export function useShadowProviders(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ShadowProviderListResponse>({
    queryKey: ["shadow-agents", "providers", orgName],
    queryFn: () => listShadowProviders(orgName, getToken),
    enabled: !!orgName,
    staleTime: Infinity,
  });
}

/** Hook to read finding counts and the latest scan; polls while a scan runs. */
export function useShadowSummary(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ShadowAgentSummary>({
    queryKey: ["shadow-agents", "summary", orgName],
    queryFn: () => getShadowSummary(orgName, getToken),
    enabled: !!orgName,
    refetchInterval: (q) =>
      isShadowScanActive(q.state.data?.latestScan?.status) ? SHADOW_SCAN_POLL_MS : false,
  });
}

export function useShadowConnections(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ShadowConnectionListResponse>({
    queryKey: ["shadow-agents", "connections", orgName],
    queryFn: () => listShadowConnections(orgName, getToken),
    enabled: !!orgName,
  });
}

export function useShadowConnection(orgName: string | undefined, connectionId: string | undefined) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ShadowConnectionResponse>({
    queryKey: ["shadow-agents", "connections", orgName, connectionId],
    queryFn: () => getShadowConnection(orgName, connectionId ?? "", getToken),
    enabled: !!orgName && !!connectionId,
  });
}

/**
 * Hook to list one page of scans; polls while one on the page is active. A
 * newer scan waiting for results can sit above the running one, so every scan
 * is checked. Without a limit, the server's default page.
 */
export function useShadowScans(orgName: string | undefined, query: ShadowScanListQuery = {}) {
  const { getToken } = useAuthHooks();
  const { limit, offset } = query;
  return useApiQuery<ShadowScanListResponse>({
    queryKey: ["shadow-agents", "scans", orgName, { limit, offset }],
    queryFn: () => listShadowScans(orgName, getToken, { limit, offset }),
    enabled: !!orgName,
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
  return useApiQuery<ShadowScanResponse>({
    queryKey: ["shadow-agents", "scans", orgName, scanId],
    queryFn: () => getShadowScan(orgName, scanId ?? "", getToken),
    enabled: !!orgName && !!scanId,
    refetchInterval: (q) =>
      isShadowScanActive(q.state.data?.status) ? SHADOW_SCAN_POLL_MS : false,
  });
}

export function useShadowFindings(orgName: string | undefined, query: ShadowFindingListQuery) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ShadowFindingListResponse>({
    queryKey: ["shadow-agents", "findings", orgName, query],
    queryFn: () => listShadowFindings(orgName, query, getToken),
    enabled: !!orgName,
  });
}

export function useShadowFinding(orgName: string | undefined, findingId: string | undefined) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ShadowFindingDetail>({
    queryKey: ["shadow-agents", "findings", orgName, "one", findingId],
    queryFn: () => getShadowFinding(orgName, findingId ?? "", getToken),
    enabled: !!orgName && !!findingId,
  });
}

/** Invalidates everything a Shadow Agent Discovery change can affect. */
function useInvalidateShadow() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["shadow-agents"] });
}

/**
 * Refreshes the agents lists and the summary. A running scan's page calls it as
 * each connector finishes, since only the scan itself is polled.
 */
export function useRefreshShadowFindings(orgName: string | undefined) {
  const queryClient = useQueryClient();
  return useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["shadow-agents", "findings", orgName] });
    void queryClient.invalidateQueries({ queryKey: ["shadow-agents", "summary", orgName] });
  }, [queryClient, orgName]);
}

/** Refreshes the sources list, for a caller whose view of it turned out to be stale. */
export function useRefreshShadowConnections(orgName: string | undefined) {
  const queryClient = useQueryClient();
  return useCallback(
    () => queryClient.invalidateQueries({ queryKey: ["shadow-agents", "connections", orgName] }),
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
    mutationFn: (body) => createShadowConnection(orgName, body, getToken),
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
    mutationFn: (body) => updateShadowConnection(orgName, connectionId ?? "", body, getToken),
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
    mutationFn: (connectionId) => deleteShadowConnection(orgName, connectionId, getToken),
    onSuccess: (_data, connectionId) => {
      // Drop the row at once: the refetch below can take a moment, and a row
      // still on screen could be deleted again (404).
      queryClient.setQueryData<ShadowConnectionListResponse>(
        ["shadow-agents", "connections", orgName],
        (old) =>
          old && { ...old, connections: old.connections.filter((c) => c.id !== connectionId) },
      );
      return invalidate();
    },
  });
}

export function useTestShadowConnection(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowConnectionTest, unknown, string>({
    showSuccess: false,
    mutationFn: (connectionId) => testShadowConnection(orgName, connectionId, getToken),
    onSuccess: () => invalidate(),
  });
}

/**
 * Tests a connection form before it is saved. Nothing is stored, so no query is
 * refreshed. A failure is shown by the form, not by a notice.
 */
export function useTestShadowConnectionDraft(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  return useApiMutation<ShadowConnectionTest, unknown, ShadowConnectionTestRequest>({
    showSuccess: false,
    showError: false,
    mutationFn: (body) => testShadowConnectionDraft(orgName, body, getToken),
  });
}

export function useStartShadowScan(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowScanResponse, unknown, ShadowScanRequest>({
    action: { verb: "start", target: "scan" },
    mutationFn: (body) => createShadowScan(orgName, body, getToken),
    onSuccess: () => invalidate(),
  });
}

/**
 * Generate command: creates a pending source code scan for a GitHub or Azure
 * DevOps connection. The response holds a scan token, so callers keep it in
 * component state only (it is never put in the query cache).
 */
export function useCreateShadowRunnerScan(orgName: string | undefined) {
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
    // The response holds a scan token: drop it from the mutation cache at once.
    gcTime: 0,
    mutationFn: ({ connectionId, ...body }) =>
      createShadowRunnerScan(orgName, connectionId, body, getToken),
    // The new pending scan shows in Scans.
    onSuccess: () => invalidate(),
  });
}

/**
 * Uploads a results file's results (or one part of them) to the scan waiting
 * for them. The dialog shows errors itself; the success notice names the part,
 * or the agents found once the scan has all its results.
 */
export function useUploadShadowScanResults(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<
    ShadowScanResultsUploadResponse,
    unknown,
    { scanId: string; results: ShadowScanResults }
  >({
    showError: false,
    // A part while others are still missing names the part; the last one, the agents.
    successMessage: (r, { results }) => {
      if (r.status === "pending" && r.partsTotal) {
        return `Part ${results.part ?? r.partsReceived} of ${r.partsTotal} uploaded`;
      }
      const agents = r.findingsCount === 1 ? "agent" : "agents";
      return `Results uploaded: ${r.findingsCount} ${agents} found`;
    },
    // The variables hold the whole results file: drop them from the cache at once.
    gcTime: 0,
    mutationFn: ({ scanId, results }) =>
      uploadShadowScanResults(orgName, scanId, results, getToken),
    // The scan, its agents and the summary change; a 409 means the scan
    // changed meanwhile: refresh it either way. A 503 (Agent Manager busy,
    // and the console tries again) changed nothing.
    onSettled: (_data, error) => {
      if ((error as { status?: number } | null)?.status === 503) return;
      return invalidate();
    },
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
      uploadShadowInventory(orgName, connectionId, file, getToken),
    onSuccess: () =>
      Promise.all(
        ["connections", "scans", "findings", "summary"].map((k) =>
          queryClient.invalidateQueries({ queryKey: ["shadow-agents", k, orgName] }),
        ),
      ),
  });
}

/** Downloads the inventory template in a format; the error shows as a notice. */
export function useDownloadShadowInventoryTemplate(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  return useApiMutation<void, unknown, ShadowInventoryFormat>({
    showSuccess: false,
    errorMessage: () => "The template could not be downloaded. Try again.",
    mutationFn: (format) => downloadShadowInventoryTemplate(orgName, format, getToken),
  });
}

/**
 * Cancels a scan that is waiting for results, queued or running. The agents
 * already found stay; unfinished connections are not scanned.
 */
export function useCancelShadowScan(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<void, unknown, string>({
    successMessage: () => "Scan cancelled",
    errorMessage: (e) =>
      (e as { status?: number })?.status === 409
        ? "The scan has already finished."
        : "The scan could not be cancelled. Try again.",
    mutationFn: (scanId) => cancelShadowScan(orgName, scanId, getToken),
    // Refreshes the summary, the scans and the scan detail. A 409 means the
    // scan finished meanwhile: refresh it either way.
    onSettled: () => invalidate(),
  });
}

/** Whether a query is of one scan: the scan itself, or the agents it found. */
function isQueryOfScan(key: QueryKey, orgName: string | undefined, scanId: string): boolean {
  if (key[0] !== "shadow-agents" || key[2] !== orgName) return false;
  if (key[1] === "scans") return key[3] === scanId;
  return key[1] === "findings" && (key[3] as { scanId?: string } | undefined)?.scanId === scanId;
}

/**
 * Deletes one finished scan, with its call results and its list of agents.
 * Agents still found are kept; agents no longer found or deleted that no
 * remaining scan lists are removed.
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
    mutationFn: (scanId) => deleteShadowScan(orgName, scanId, getToken),
    // Refreshes what Clear scans refreshes. Once the scan is gone, its own page and
    // agents are left out: they would only fetch a 404 while that page goes back.
    onSettled: (_data, error, scanId) => {
      const gone = !error || (error as { status?: number })?.status === 404;
      return queryClient.invalidateQueries({
        queryKey: ["shadow-agents"],
        predicate: (q) => !gone || !isQueryOfScan(q.queryKey, orgName, scanId),
      });
    },
  });
}

/**
 * Deletes the finished scans. Agents still found are kept; agents no longer found or
 * deleted that no remaining scan lists are removed.
 */
export function useClearShadowScans(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowScanClearResponse, unknown, void>({
    successMessage: (r) => (r.deleted === 1 ? "1 scan cleared" : `${r.deleted} scans cleared`),
    mutationFn: () => clearShadowScans(orgName, getToken),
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
    mutationFn: (body) => onboardShadowFinding(orgName, findingId ?? "", body, getToken),
    onSuccess: () => invalidate(),
  });
}

/** Deletes an agent, on every connection that found it. */
export function useDeleteShadowFinding(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<void, unknown, string>({
    action: { verb: "delete", target: "agent" },
    mutationFn: (findingId) => deleteShadowFinding(orgName, findingId, getToken),
    onSuccess: () => invalidate(),
  });
}

/** Whether the key is the one agent's own page query. */
function isQueryOfFinding(key: QueryKey, orgName: string | undefined, findingId: string): boolean {
  return key[0] === "shadow-agents" && key[1] === "findings" && key[2] === orgName &&
    key[3] === "one" && key[4] === findingId;
}

/**
 * Deletes an agent from the agent registry: its page or its row. An agent already gone (404,
 * another admin deleted it) counts as deleted. Its own page is not refetched once it is gone,
 * as that page goes back to the list.
 */
export function useDeleteUnmanagedAgent(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, string>({
    action: { verb: "delete", target: "agent" },
    mutationFn: async (findingId) => {
      try {
        await deleteShadowFinding(orgName, findingId, getToken);
      } catch (e) {
        if (!isNotFoundError(e)) throw e;
      }
    },
    onSettled: (_data, error, findingId) =>
      queryClient.invalidateQueries({
        queryKey: ["shadow-agents"],
        predicate: (q) => !!error || !isQueryOfFinding(q.queryKey, orgName, findingId),
      }),
  });
}

/** How many deletes a selection delete sends at once. */
const SELECTION_DELETE_CONCURRENCY = 5;

/** The agents a selection delete removed (or found already gone) and those it could not. */
export interface ShadowFindingSelectionDeleteResult {
  deleted: string[];
  failed: string[];
}

/** "Deleted 12 agents", or "Deleted 10 of 12 agents. 2 could not be deleted." */
export function selectionDeleteMessage({ deleted, failed }: ShadowFindingSelectionDeleteResult) {
  const total = deleted.length + failed.length;
  const agents = (n: number) => (n === 1 ? "agent" : "agents");
  if (failed.length === 0) return `Deleted ${total} ${agents(total)}`;
  return `Deleted ${deleted.length} of ${total} ${agents(total)}. ` +
    `${failed.length} could not be deleted.`;
}

/** Some of a selection could not be deleted. Thrown so the error notice goes the usual way. */
export class ShadowFindingSelectionDeleteError extends Error {
  readonly result: ShadowFindingSelectionDeleteResult;
  constructor(result: ShadowFindingSelectionDeleteResult) {
    super(selectionDeleteMessage(result));
    this.name = "ShadowFindingSelectionDeleteError";
    this.result = result;
  }
}

/**
 * An ended session (401) or a token that could not be had: the request wrapper logs out or
 * marks the session expired, so it must reach the wrapper rather than count as a failed agent.
 */
function isAuthError(e: unknown): boolean {
  const err = e as { status?: number; response?: { status?: number }; code?: unknown } | null;
  if ((err?.status ?? err?.response?.status) === 401) return true;
  return typeof err?.code === "string" && err.code.startsWith("SPA-AUTH_CLIENT");
}

/**
 * Deletes the chosen agents, each on every connection that found it. The only bulk endpoint
 * deletes every agent of the organization, so this sends one delete per agent, a few at a
 * time. An agent already gone (404) counts as deleted. One notice and one refresh at the end:
 * the success notice, or an error naming how many could not be deleted. A session or token
 * error stops the deletes and is rethrown, for the wrapper's auth handling.
 */
export function useDeleteShadowFindingSelection(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowFindingSelectionDeleteResult, unknown, readonly string[]>({
    action: { verb: "delete", target: "agents" },
    successMessage: (result) => selectionDeleteMessage(result),
    errorMessage: (e) =>
      e instanceof ShadowFindingSelectionDeleteError
        ? e.message
        : "The agents could not be deleted. Try again.",
    mutationFn: async (ids) => {
      const result: ShadowFindingSelectionDeleteResult = { deleted: [], failed: [] };
      let authError: unknown;
      let next = 0;
      const worker = async () => {
        while (next < ids.length && authError === undefined) {
          const id = ids[next];
          next += 1;
          try {
            await deleteShadowFinding(orgName, id, getToken);
            result.deleted.push(id);
          } catch (e) {
            if (isAuthError(e)) {
              authError ??= e;
            } else {
              (isNotFoundError(e) ? result.deleted : result.failed).push(id);
            }
          }
        }
      };
      const workers = Math.min(SELECTION_DELETE_CONCURRENCY, ids.length);
      // Every worker finishes its request in flight before this settles, so the refresh
      // below sees every delete that went through.
      await Promise.all(Array.from({ length: workers }, worker));
      if (authError !== undefined) throw authError;
      if (result.failed.length > 0) throw new ShadowFindingSelectionDeleteError(result);
      return result;
    },
    // Also after an error: the agents deleted before it are gone from the lists.
    onSettled: () => invalidate(),
  });
}

/** Deletes every agent of the organization. Platforms and scans are kept. */
export function useDeleteShadowFindings(orgName: string | undefined) {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateShadow();
  return useApiMutation<ShadowFindingClearResponse, unknown, void>({
    successMessage: (r) => (r.deleted === 1 ? "1 agent deleted" : `${r.deleted} agents deleted`),
    mutationFn: () => deleteShadowFindings(orgName, getToken),
    onSuccess: () => invalidate(),
  });
}
