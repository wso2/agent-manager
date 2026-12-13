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
import type {
  CreateLLMAPIKeyRequest,
  CreateLLMAPIKeyResponse,
  CreateLLMProxyAPIKeyPathParams,
  DeleteLLMProxyPathParams,
  GetLLMProxyPathParams,
  ListAPIKeysResponse,
  ListLLMProxiesPathParams,
  ListLLMProxyAPIKeysPathParams,
  LLMProxyListResponse,
  LlmProxyDocument,
  RevokeLLMProxyAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateLLMProxyAPIKeyPathParams,
  UpdateLLMProxyPathParams,
} from "@agent-management-platform/types";
import {
  createLLMProxy,
  createLLMProxyAPIKey,
  deleteLLMProxy,
  getLLMProxy,
  listLLMProxies,
  listLLMProxyAPIKeys,
  revokeLLMProxyAPIKey,
  rotateLLMProxyAPIKey,
  updateLLMProxy,
} from "../apis/llm-proxies";

interface PaginationQuery {
  limit?: number;
  offset?: number;
}

// Proxies

// proxyOrgKey names the signed-in org for a cache key. The file and no-auth
// modes carry `orgId`; a ThunderID token carries the org as `ouHandle`.
function proxyOrgKey(
  userInfo: { orgId?: string; ouHandle?: string } | undefined,
): string | undefined {
  return userInfo?.orgId ?? userInfo?.ouHandle;
}

export function useListLLMProxies(
  params: ListLLMProxiesPathParams,
  query?: PaginationQuery,
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken, userInfo, isLoadingAccessToken } = useAuthHooks();
  return useApiQuery<LLMProxyListResponse>({
    // The org comes from the token, so it keys the cache: two orgs can share
    // a project and proxy name. Wait for the token claims, so nothing is
    // cached under a key that has no org yet.
    queryKey: ["llm-proxies", proxyOrgKey(userInfo), params, query],
    queryFn: () => listLLMProxies(params, query, getToken),
    enabled: gatewayPresent && !isLoadingAccessToken && !!params.projName,
  });
}

export function useGetLLMProxy(params: GetLLMProxyPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken, userInfo, isLoadingAccessToken } = useAuthHooks();
  return useApiQuery<LlmProxyDocument>({
    queryKey: ["llm-proxy", proxyOrgKey(userInfo), params],
    queryFn: () => getLLMProxy(params, getToken),
    enabled:
      gatewayPresent && !isLoadingAccessToken && !!params.projName && !!params.proxyId,
  });
}

export function useCreateLLMProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<LlmProxyDocument, unknown, LlmProxyDocument>({
    action: { verb: 'create', target: 'llm proxy' },
    mutationFn: (body) => createLLMProxy(body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxies"] });
    },
  });
}

export function useUpdateLLMProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LlmProxyDocument,
    unknown,
    { params: UpdateLLMProxyPathParams; body: LlmProxyDocument }
  >({
    action: { verb: 'update', target: 'llm proxy' },
    mutationFn: ({ params, body }) => updateLLMProxy(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxies"] });
      queryClient.invalidateQueries({ queryKey: ["llm-proxy"] });
    },
  });
}

export function useDeleteLLMProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteLLMProxyPathParams>({
    action: { verb: 'delete', target: 'llm proxy' },
    mutationFn: (params) => deleteLLMProxy(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxies"] });
    },
  });
}

// LLM API Keys — proxy

export function useListLLMProxyAPIKeys(params: ListLLMProxyAPIKeysPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken, userInfo, isLoadingAccessToken } = useAuthHooks();
  return useApiQuery<ListAPIKeysResponse>({
    queryKey: [
      "llm-proxy-api-keys", proxyOrgKey(userInfo), params.projName, params.proxyId,
    ],
    queryFn: () => listLLMProxyAPIKeys(params, getToken),
    enabled:
      gatewayPresent && !isLoadingAccessToken && !!(params.projName && params.proxyId),
  });
}

export function useCreateLLMProxyAPIKey() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    CreateLLMAPIKeyResponse,
    unknown,
    { params: CreateLLMProxyAPIKeyPathParams; body: CreateLLMAPIKeyRequest }
  >({
    action: { verb: 'create', target: 'llm proxy api key' },
    mutationFn: ({ params, body }) => createLLMProxyAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxy"] });
      queryClient.invalidateQueries({ queryKey: ["llm-proxy-api-keys"] });
    },
  });
}

export function useRotateLLMProxyAPIKey() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    RotateLLMAPIKeyResponse,
    unknown,
    { params: RotateLLMProxyAPIKeyPathParams; body: RotateLLMAPIKeyRequest }
  >({
    action: { verb: 'rotate', target: 'llm proxy api key' },
    mutationFn: ({ params, body }) => rotateLLMProxyAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxy-api-keys"] });
    },
  });
}

export function useRevokeLLMProxyAPIKey() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, RevokeLLMProxyAPIKeyPathParams>({
    action: { verb: 'revoke', target: 'llm proxy api key' },
    mutationFn: (params) => revokeLLMProxyAPIKey(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxy"] });
      queryClient.invalidateQueries({ queryKey: ["llm-proxy-api-keys"] });
    },
  });
}
