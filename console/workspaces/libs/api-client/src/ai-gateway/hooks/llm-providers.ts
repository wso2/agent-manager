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
import { POLL_INTERVAL, transitionRefetchInterval } from "../../shared/utils";
import type {
  CreateLLMAPIKeyRequest,
  CreateLLMAPIKeyResponse,
  CreateLLMProviderAPIKeyPathParams,
  CreateLLMProviderPathParams,
  CreateLLMProviderRequest,
  CreateLLMProviderTemplatePathParams,
  CreateLLMProviderTemplateRequest,
  CreateLLMProxyAPIKeyPathParams,
  DeleteLLMProviderPathParams,
  DeleteLLMProviderTemplatePathParams,
  DeleteLLMProxyPathParams,
  GetLLMProviderPathParams,
  GetLLMProviderTemplatePathParams,
  GetLLMProxyPathParams,
  ListAPIKeysResponse,
  ListLLMDeploymentsPathParams,
  ListLLMProviderAPIKeysPathParams,
  ListLLMProxyAPIKeysPathParams,
  ListLLMProviderConsumersPathParams,
  ListLLMProviderTemplatesPathParams,
  ListLLMProvidersPathParams,
  ListLLMProxiesPathParams,
  LLMDeploymentListResponse,
  LLMDeploymentResponse,
  LLMProviderConsumerListResponse,
  LLMProviderListResponse,
  LLMProviderResponse,
  LLMProviderTemplateListResponse,
  LLMProviderTemplateResponse,
  LLMProxyListResponse,
  LlmProxyDocument,
  RestoreLLMDeploymentPathParams,
  RestoreLLMDeploymentQuery,
  RevokeLLMProviderAPIKeyPathParams,
  RevokeLLMProxyAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateLLMProviderAPIKeyPathParams,
  RotateLLMProxyAPIKeyPathParams,
  UpdateLLMProviderPathParams,
  UpdateLLMProviderRequest,
  UpdateLLMProviderTemplatePathParams,
  UpdateLLMProxyPathParams,
} from "@agent-management-platform/types";
import {
  createLLMProvider,
  createLLMProviderAPIKey,
  createLLMProviderTemplate,
  createLLMProxy,
  createLLMProxyAPIKey,
  deleteLLMProvider,
  deleteLLMProviderTemplate,
  deleteLLMProxy,
  getLLMProvider,
  getLLMProviderTemplate,
  getLLMProxy,
  listLLMDeployments,
  listLLMProviderAPIKeys,
  listLLMProviderConsumers,
  listAllLLMProviders,
  listLLMProviders,
  listLLMProviderTemplates,
  listLLMProxies,
  listLLMProxyAPIKeys,
  restoreLLMDeployment,
  revokeLLMProviderAPIKey,
  revokeLLMProxyAPIKey,
  rotateLLMProviderAPIKey,
  rotateLLMProxyAPIKey,
  updateLLMProvider,
  documentFromCreateRequest,
  documentFromUpdateRequest,
  providerFromDocument,
  providerListFromDocuments,
  templateDocumentFromRequest,
  templateFromDocument,
  templateListFromDocuments,
  updateLLMProviderTemplate,
  updateLLMProxy,
} from "../apis/llm-providers";

interface PaginationQuery {
  limit?: number;
  offset?: number;
}

// Templates

export function useListLLMProviderTemplates(
  params: ListLLMProviderTemplatesPathParams,
  query?: PaginationQuery,
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderTemplateListResponse>({
    queryKey: ["llm-provider-templates", params, query],
    queryFn: async () =>
      templateListFromDocuments(await listLLMProviderTemplates(params, query, getToken)),
    enabled: gatewayPresent && !!params.orgName,
  });
}

export function useGetLLMProviderTemplate(params: GetLLMProviderTemplatePathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderTemplateResponse>({
    queryKey: ["llm-provider-template", params],
    queryFn: async () => templateFromDocument(await getLLMProviderTemplate(params, getToken)),
    enabled: gatewayPresent && !!params.orgName && !!params.templateId,
  });
}

export function useCreateLLMProviderTemplate() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProviderTemplateResponse,
    unknown,
    { params: CreateLLMProviderTemplatePathParams; body: CreateLLMProviderTemplateRequest }
  >({
    action: { verb: 'create', target: 'llm provider template' },
    mutationFn: async ({ params, body }) =>
      templateFromDocument(
        await createLLMProviderTemplate(params, templateDocumentFromRequest(body), getToken),
      ),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider-templates"] });
    },
  });
}

export function useUpdateLLMProviderTemplate() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProviderTemplateResponse,
    unknown,
    { params: UpdateLLMProviderTemplatePathParams; body: CreateLLMProviderTemplateRequest }
  >({
    action: { verb: 'update', target: 'llm provider template' },
    mutationFn: async ({ params, body }) =>
      templateFromDocument(
        await updateLLMProviderTemplate(params, templateDocumentFromRequest(body), getToken),
      ),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider-templates"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider-template"] });
    },
  });
}

export function useDeleteLLMProviderTemplate() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteLLMProviderTemplatePathParams>({
    action: { verb: 'delete', target: 'llm provider template' },
    mutationFn: (params) => deleteLLMProviderTemplate(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider-templates"] });
    },
  });
}

// Providers

export function useListLLMProviders(
  params: ListLLMProvidersPathParams,
  query?: PaginationQuery,
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderListResponse>({
    queryKey: ["llm-providers", params, query],
    queryFn: async () =>
      providerListFromDocuments(await listLLMProviders(params, query, getToken)),
    enabled: gatewayPresent && !!params.orgName,
  });
}

/** Lists every LLM provider in an org, for pickers that must offer all of them. */
export function useListAllLLMProviders(params: ListLLMProvidersPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderListResponse>({
    queryKey: ["llm-providers", "all", params],
    queryFn: async () => providerListFromDocuments(await listAllLLMProviders(params, getToken)),
    enabled: gatewayPresent && !!params.orgName,
  });
}

export function useGetLLMProvider(params: GetLLMProviderPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderResponse>({
    queryKey: ["llm-provider", params],
    queryFn: async () => providerFromDocument(await getLLMProvider(params, getToken)),
    enabled: gatewayPresent && !!params.orgName && !!params.providerId,
  });
}

export function useCreateLLMProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProviderResponse,
    unknown,
    { params: CreateLLMProviderPathParams; body: CreateLLMProviderRequest }
  >({
    action: { verb: 'create', target: 'llm provider' },
    mutationFn: async ({ params, body }) =>
      providerFromDocument(
        await createLLMProvider(params, documentFromCreateRequest(body), getToken),
      ),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
      queryClient.invalidateQueries({ queryKey: ["catalog", "llm-providers"] });
    },
  });
}

export function useUpdateLLMProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProviderResponse,
    unknown,
    { params: UpdateLLMProviderPathParams; body: UpdateLLMProviderRequest }
  >({
    action: { verb: 'update', target: 'llm provider' },
    mutationFn: async ({ params, body }) => {
      // metadata.name must be the handle; the path's providerId may be a UUID.
      if (!body.id) {
        throw new Error("The LLM provider's handle is required to update it");
      }
      return providerFromDocument(
        await updateLLMProvider(
          params,
          documentFromUpdateRequest(body.id, body),
          getToken,
        ),
      );
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider"] });
      // An update can change `gateways`, which deploys/undeploys; invoke URLs
      // derived from ["llm-deployments"] must refetch or they go stale.
      queryClient.invalidateQueries({ queryKey: ["llm-deployments"] });
    },
  });
}

export function useDeleteLLMProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteLLMProviderPathParams>({
    action: { verb: 'delete', target: 'llm provider' },
    mutationFn: (params) => deleteLLMProvider(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
    },
  });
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

// Deployments

export function useListLLMDeployments(
  params: ListLLMDeploymentsPathParams,
  query?: { gatewayId?: string; status?: string },
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMDeploymentListResponse>({
    queryKey: ["llm-deployments", params, query],
    queryFn: () => listLLMDeployments(params, query, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.providerId,
    refetchInterval: (q) =>
      q.state.data?.some((d) => transitionRefetchInterval(d) !== false)
        ? POLL_INTERVAL
        : false,
  });
}

export function useRestoreLLMDeployment() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMDeploymentResponse,
    unknown,
    { params: RestoreLLMDeploymentPathParams; query: RestoreLLMDeploymentQuery }
  >({
    action: { verb: 'restore', target: 'llm deployment' },
    mutationFn: ({ params, query }) => restoreLLMDeployment(params, query, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-deployments"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider"] });
    },
  });
}

// Consumers

export function useListLLMProviderConsumers(params: ListLLMProviderConsumersPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderConsumerListResponse>({
    queryKey: ["llm-provider-consumers", params],
    queryFn: () => listLLMProviderConsumers(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.providerId,
  });
}

// LLM API Keys — provider

export function useListLLMProviderAPIKeys(params: ListLLMProviderAPIKeysPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ListAPIKeysResponse>({
    queryKey: ["llm-provider-api-keys", params.orgName, params.providerId],
    queryFn: () => listLLMProviderAPIKeys(params, getToken),
    enabled: gatewayPresent && !!(params.orgName && params.providerId),
  });
}

/**
 * The API keys of several LLM providers at once, by provider UUID, for pickers that span
 * providers (a budget's API key consumer). A provider whose keys can't be listed contributes
 * none; `failed` says so, except for one the user may not list (403), which is just empty.
 */
export function useListLLMProvidersAPIKeys(orgName: string | undefined, providerUuids: string[]) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  const query = useApiQuery({
    queryKey: ["llm-provider-api-keys", orgName, "of", providerUuids],
    queryFn: async () => {
      const answers = await Promise.allSettled(
        providerUuids.map((providerId) =>
          listLLMProviderAPIKeys({ orgName, providerId }, getToken),
        ),
      );
      const errors = answers.flatMap((a) =>
        a.status === "rejected" ? [a.reason as { status?: number; code?: string }] : [],
      );
      // An ended session is not one provider's failure: the shared handling must see it.
      // The sign-in library's errors carry a code and no status.
      // IV02 first: it is the one that signs out.
      const expired =
        errors.find((e) => e.code === "SPA-AUTH_CLIENT-VM-IV02") ??
        errors.find(
          (e) => e.status === 401 || String(e.code).startsWith("SPA-AUTH"),
        );
      if (expired) throw expired;
      return {
        keys: answers.flatMap((a, i) =>
          a.status === "fulfilled"
            ? (a.value.keys ?? []).map((key) => ({ providerId: providerUuids[i], key }))
            : [],
        ),
        failed: errors.some((e) => e.status !== 403),
      };
    },
    enabled: gatewayPresent && !!orgName && providerUuids.length > 0,
    retry: false,
    silent: true,
  });
  return {
    keys: query.data?.keys ?? [],
    failed: query.isError || !!query.data?.failed,
    isLoading: query.isLoading,
    retry: () => void query.refetch(),
  };
}

export function useCreateLLMProviderAPIKey() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    CreateLLMAPIKeyResponse,
    unknown,
    { params: CreateLLMProviderAPIKeyPathParams; body: CreateLLMAPIKeyRequest }
  >({
    action: { verb: 'create', target: 'llm provider api key' },
    mutationFn: ({ params, body }) => createLLMProviderAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider-api-keys"] });
    },
  });
}

export function useRotateLLMProviderAPIKey() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    RotateLLMAPIKeyResponse,
    unknown,
    { params: RotateLLMProviderAPIKeyPathParams; body: RotateLLMAPIKeyRequest }
  >({
    action: { verb: 'rotate', target: 'llm provider api key' },
    mutationFn: ({ params, body }) => rotateLLMProviderAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider-api-keys"] });
    },
  });
}

export function useRevokeLLMProviderAPIKey() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, RevokeLLMProviderAPIKeyPathParams>({
    action: { verb: 'revoke', target: 'llm provider api key' },
    mutationFn: (params) => revokeLLMProviderAPIKey(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider-api-keys"] });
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
