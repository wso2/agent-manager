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

import { hashKey, useIsMutating, useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import type {
  A2AProxy,
  A2AProxyPathParams,
  ListA2AProxiesPathParams,
  SetA2AProxyRequest,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import {
  createA2AProxy, deleteA2AProxy, getA2AProxy, listA2AProxies, refreshA2AProxy,
  updateA2AProxy,
} from "../apis/a2a-proxy";
import { A2A_PROXIES_KEY, a2aProxyQueryKey, invalidateA2AQueries } from "./a2a-query-keys";
import { readAllPages } from "../../shared/pagination";
import { nullIfNotFound, POLL_INTERVAL, transitionRefetchInterval } from "../../shared/utils";

/** Every A2A proxy in a project, read page by page, and again while a gateway is deploying one. */
export function useListA2AProxies(params: ListA2AProxiesPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<A2AProxy[]>({
    queryKey: [A2A_PROXIES_KEY, params],
    queryFn: () =>
      readAllPages(async (limit, offset) => {
        const page = await listA2AProxies(params, { limit, offset }, getToken);
        return { items: page.list, total: page.pagination.total };
      }),
    enabled: !!(params.orgName && params.projName),
    refetchInterval: (q) =>
      q.state.data?.some((p) => transitionRefetchInterval({ status: p.status?.state }) !== false)
        ? POLL_INTERVAL
        : false,
  });
}

/** Resolves to null while the environment is direct (a 404). */
export function useGetA2AProxy(params: A2AProxyPathParams, options: { enabled?: boolean } = {}) {
  const { getToken } = useAuthHooks();
  return useApiQuery<A2AProxy | null>({
    queryKey: a2aProxyQueryKey(params),
    queryFn: () => nullIfNotFound(getA2AProxy(params, getToken)),
    enabled: (options.enabled ?? true) &&
      !!(params.orgName && params.projName && params.agentName && params.envId),
    refetchInterval: (q) => transitionRefetchInterval({ status: q.state.data?.status?.state }),
    retry: false,
    silent: true,
  });
}

const setA2AProxyMutationKey = ["a2a-proxy", "set"] as const;

/** True while a routing save for this agent environment is in flight, from any component. */
export function useIsSavingA2AProxy(params: A2AProxyPathParams): boolean {
  const key = hashKey(a2aProxyQueryKey(params));
  return useIsMutating({
    mutationKey: setA2AProxyMutationKey,
    predicate: (m) => {
      const p = (m.state.variables as { params?: A2AProxyPathParams } | undefined)?.params;
      return !!p && hashKey(a2aProxyQueryKey(p)) === key;
    },
  }) > 0;
}

export function useSetA2AProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  // create routes a direct agent; otherwise the existing proxy is updated.
  type Vars = { params: A2AProxyPathParams; body: SetA2AProxyRequest; create: boolean };
  return useApiMutation<void, unknown, Vars>({
    mutationKey: setA2AProxyMutationKey,
    action: { verb: "update", target: "gateway routing" },
    // In mutationFn (onSuccess is not awaited) and in finally, as a card save may defer to it.
    mutationFn: async ({ params, body, create }) => {
      try {
        await (create ? createA2AProxy : updateA2AProxy)(params, body, getToken);
      } finally {
        await invalidateA2AQueries(queryClient, params);
      }
    },
  });
}

export function useDeleteA2AProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, A2AProxyPathParams>({
    action: { verb: "remove", target: "gateway routing" },
    // Known direct now, so unmounted readers do not briefly show the old routing.
    mutationFn: async (params) => {
      await deleteA2AProxy(params, getToken);
      queryClient.setQueryData(a2aProxyQueryKey(params), null);
      await invalidateA2AQueries(queryClient, params);
    },
  });
}

export function useRefreshA2AProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, A2AProxyPathParams>({
    action: { verb: "update", target: "gateway routing" },
    successMessage: "Gateway republish queued",
    mutationFn: async (params) => {
      await refreshA2AProxy(params, getToken);
      await invalidateA2AQueries(queryClient, params);
    },
  });
}
