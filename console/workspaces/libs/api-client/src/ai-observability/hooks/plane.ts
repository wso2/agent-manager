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

import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import type {
  ObservabilityPlane,
  ObservabilityPlaneAddresses,
  ObservabilityPlaneCredential,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { nullIfNotFound } from "../../shared/utils";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import {
  connectObservabilityPlane,
  disconnectObservabilityPlane,
  getObservabilityPlane,
  rotateObservabilityPlaneCredential,
} from "../apis/plane";

const PLANE_KEY = ["observability-plane"];

/** After a connect or disconnect, the setup's addresses and every span key shown are stale. */
async function planeSwitched(qc: QueryClient): Promise<void> {
  // A span key the old plane signed is refused by the new plane's collector.
  qc.removeQueries({ queryKey: ["span-key"] });
  await qc.invalidateQueries({ queryKey: ["observability-setup"] });
}

/**
 * The organization's own plane, for a user who may manage it; null once it has none.
 * `pollMs` reads it again that often, to follow whether the plane calls.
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
  return useApiMutation<ObservabilityPlaneCredential, unknown, ObservabilityPlaneAddresses>({
    mutationFn: (body) => connectObservabilityPlane(body, getToken),
    // The page shows the failure beside the addresses the admin typed.
    showError: false,
    gcTime: 0,
    onSuccess: () => {
      // The wait for the new plane's first call starts from nothing read before.
      qc.removeQueries({ queryKey: PLANE_KEY });
      void planeSwitched(qc);
    },
  });
}

/** Makes a new credential for the plane, kept as the connect's is: only in the answer. */
export function useRotateObservabilityPlaneCredential() {
  const { getToken } = useAuthHooks();
  const qc = useQueryClient();
  return useApiMutation<ObservabilityPlaneCredential, unknown, void>({
    mutationFn: () => rotateObservabilityPlaneCredential(getToken),
    showError: false,
    gcTime: 0,
    onSuccess: () => void qc.invalidateQueries({ queryKey: PLANE_KEY }),
  });
}

/** Disconnects the plane; the organization goes back to the shared plane. */
export function useDisconnectObservabilityPlane() {
  const { getToken } = useAuthHooks();
  const qc = useQueryClient();
  return useApiMutation<void, unknown, void>({
    mutationFn: () => disconnectObservabilityPlane(getToken),
    successMessage: "Observability plane disconnected",
    showError: false,
    onSuccess: async () => {
      // The setup answers the shared plane first, so nothing reads the removed plane again.
      await planeSwitched(qc);
      qc.removeQueries({ queryKey: PLANE_KEY });
    },
  });
}
