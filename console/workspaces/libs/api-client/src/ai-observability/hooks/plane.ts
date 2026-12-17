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
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import type {
  ConnectObservabilityPlaneRequest,
  ObservabilityPlane,
  ObservabilityPlaneCredential,
  ObservabilityPlaneJoinCode,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { nullIfNotFound } from "../../shared/utils";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import {
  connectObservabilityPlane,
  createObservabilityPlaneJoinCode,
  disconnectObservabilityPlane,
  getObservabilityPlane,
  joinObservabilityPlane,
  newObservabilityPlaneCredential,
  removeObservabilityPlaneOrganization,
} from "../apis/plane";

const PLANE_KEY = ["observability-plane"];

/** After a plane change, the plane and the setup are read again. */
async function observabilityPlaneChanged(qc: QueryClient): Promise<void> {
  await Promise.all([
    qc.invalidateQueries({ queryKey: ["observability-setup"] }),
    qc.invalidateQueries({ queryKey: PLANE_KEY }),
  ]);
}

/** After the organization moves, the setup's addresses and every span key shown are stale. */
async function observabilityPlaneMoved(qc: QueryClient): Promise<void> {
  // A span key the old plane signed is for the old plane's collector.
  qc.removeQueries({ queryKey: ["span-key"] });
  await observabilityPlaneChanged(qc);
}

/** Drops what the organization's move made stale, for a page that sees the move happen. */
export function useObservabilityPlaneMoved(): () => Promise<void> {
  const qc = useQueryClient();
  return useCallback(() => observabilityPlaneMoved(qc), [qc]);
}

/**
 * The plane the organization connected or joined, for a user who may manage it; null when it has
 * none. `pollMs` reads it again that often, to follow whether its channel is open.
 */
export function useObservabilityPlane(enabled: boolean, pollMs?: number) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent("ai-observability");
  return useApiQuery<ObservabilityPlane | null>({
    queryKey: PLANE_KEY,
    // A 404 replaces a plane read before, so nothing shows a plane that is gone.
    queryFn: () => nullIfNotFound(getObservabilityPlane(getToken)),
    enabled: enabled && present,
    refetchInterval: pollMs ?? false,
    staleTime: 0,
  });
}

/**
 * Connects the organization's own plane. Its credential is only in the answer, never in a query
 * cache, and the mutation is dropped as soon as the page that shows it is gone.
 */
export function useConnectObservabilityPlane() {
  const { getToken } = useAuthHooks();
  const qc = useQueryClient();
  return useApiMutation<ObservabilityPlaneCredential, unknown, ConnectObservabilityPlaneRequest>({
    mutationFn: (body) => connectObservabilityPlane(body, getToken),
    // The page shows the failure beside what the admin typed.
    showError: false,
    gcTime: 0,
    onSuccess: () => {
      // A plane read before is gone, so the wait for the new one never starts at Connected.
      qc.removeQueries({ queryKey: PLANE_KEY });
      void qc.invalidateQueries({ queryKey: ["observability-setup"] });
    },
  });
}

/** Makes a new credential for the plane, kept as the connect's is: only in the answer. */
export function useNewObservabilityPlaneCredential() {
  const { getToken } = useAuthHooks();
  const qc = useQueryClient();
  return useApiMutation<ObservabilityPlaneCredential, unknown, void>({
    mutationFn: () => newObservabilityPlaneCredential(getToken),
    showError: false,
    gcTime: 0,
    onSuccess: () => void qc.invalidateQueries({ queryKey: PLANE_KEY }),
  });
}

/** Makes a join code, kept only in the answer. */
export function useCreateObservabilityPlaneJoinCode() {
  const { getToken } = useAuthHooks();
  return useApiMutation<ObservabilityPlaneJoinCode, unknown, void>({
    mutationFn: () => createObservabilityPlaneJoinCode(getToken),
    showError: false,
    gcTime: 0,
  });
}

/** Joins a plane another organization runs; the organization moves onto it at once. */
export function useJoinObservabilityPlane() {
  const { getToken } = useAuthHooks();
  const qc = useQueryClient();
  return useApiMutation<ObservabilityPlane, unknown, string>({
    mutationFn: (code) => joinObservabilityPlane(code, getToken),
    successMessage: "Joined the observability plane",
    showError: false,
    gcTime: 0,
    onSuccess: () => observabilityPlaneMoved(qc),
  });
}

/** Removes an organization from the caller's plane. */
export function useRemoveObservabilityPlaneOrganization() {
  const { getToken } = useAuthHooks();
  const qc = useQueryClient();
  return useApiMutation<void, unknown, string>({
    mutationFn: (orgId) => removeObservabilityPlaneOrganization(orgId, getToken),
    successMessage: "Organization removed from the plane",
    errorMessage: "Couldn't remove the organization from the plane",
    onSuccess: () => observabilityPlaneChanged(qc),
  });
}

/** Leaves or disconnects the plane; the organization goes back to the shared plane, or none. */
export function useDisconnectObservabilityPlane() {
  const { getToken } = useAuthHooks();
  const qc = useQueryClient();
  return useApiMutation<void, unknown, void>({
    mutationFn: () => disconnectObservabilityPlane(getToken),
    showError: false,
    onSuccess: () => observabilityPlaneMoved(qc),
  });
}
