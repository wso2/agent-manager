/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useQueries, useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { POLL_INTERVAL, transitionRefetchInterval } from "../../shared/utils";
import type {
  CreateLLMAPIKeyRequest,
  CreateLLMAPIKeyResponse,
  CreateLLMDeploymentPathParams,
  DeployLLMProviderRequest,
  CreateLLMProviderAPIKeyPathParams,
  CreateLLMProviderPathParams,
  CreateLLMProviderRequest,
  CreateLLMProviderTemplatePathParams,
  CreateLLMProviderTemplateRequest,
  CreateLLMProxyAPIKeyPathParams,
  CreateLLMProxyPathParams,
  CreateLLMProxyRequest,
  DeleteLLMDeploymentPathParams,
  DeleteLLMProviderPathParams,
  DeleteLLMProviderTemplatePathParams,
  DeleteLLMProxyPathParams,
  GetLLMDeploymentPathParams,
  GetLLMProviderPathParams,
  GetLLMProviderTemplatePathParams,
  GetLLMProxyPathParams,
  ListAPIKeysResponse,
  ListLLMDeploymentsPathParams,
  ListLLMProviderAPIKeysPathParams,
  ListLLMProxyAPIKeysPathParams,
  ListLLMProviderConsumersPathParams,
  ListLLMProviderProxiesPathParams,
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
  LLMProxyResponse,
  RestoreLLMDeploymentPathParams,
  RestoreLLMDeploymentQuery,
  RevokeLLMProviderAPIKeyPathParams,
  RevokeLLMProxyAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateLLMProviderAPIKeyPathParams,
  RotateLLMProxyAPIKeyPathParams,
  UndeployLLMProviderPathParams,
  UndeployLLMProviderQuery,
  UpdateLLMProviderPathParams,
  UpdateLLMProviderRequest,
  UpdateLLMProviderTemplatePathParams,
  UpdateLLMProviderTemplateRequest,
  UpdateLLMProxyPathParams,
  UpdateLLMProxyRequest,
} from "@agent-management-platform/types";
import {
  createLLMDeployment,
  createLLMProvider,
  createLLMProviderAPIKey,
  createLLMProviderTemplate,
  createLLMProxy,
  createLLMProxyAPIKey,
  deleteLLMDeployment,
  deleteLLMProvider,
  deleteLLMProviderTemplate,
  deleteLLMProxy,
  getLLMDeployment,
  getLLMProvider,
  getLLMProviderTemplate,
  getLLMProxy,
  listLLMDeployments,
  listLLMProviderAPIKeys,
  listLLMProviderConsumers,
  listLLMProviderProxies,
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
  undeployLLMProvider,
  updateLLMProvider,
  documentFromCreateRequest,
  documentFromUpdateRequest,
  providerFromDocument,
  providerListFromDocuments,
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
    queryFn: () => listLLMProviderTemplates(params, query, getToken),
    enabled: gatewayPresent && !!params.orgName,
  });
}

export function useGetLLMProviderTemplate(params: GetLLMProviderTemplatePathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderTemplateResponse>({
    queryKey: ["llm-provider-template", params],
    queryFn: () => getLLMProviderTemplate(params, getToken),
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
    mutationFn: ({ params, body }) =>
      createLLMProviderTemplate(params, body, getToken),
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
    { params: UpdateLLMProviderTemplatePathParams; body: UpdateLLMProviderTemplateRequest }
  >({
    action: { verb: 'update', target: 'llm provider template' },
    mutationFn: ({ params, body }) =>
      updateLLMProviderTemplate(params, body, getToken),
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

export function useListLLMProviderProxies(
  params: ListLLMProviderProxiesPathParams,
  query?: PaginationQuery,
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProxyListResponse>({
    queryKey: ["llm-provider-proxies", params, query],
    queryFn: () => listLLMProviderProxies(params, query, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.providerId,
  });
}

export function useListLLMProxies(
  params: ListLLMProxiesPathParams,
  query?: PaginationQuery,
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProxyListResponse>({
    queryKey: ["llm-proxies", params, query],
    queryFn: () => listLLMProxies(params, query, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.projName,
  });
}

export function useGetLLMProxy(params: GetLLMProxyPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProxyResponse>({
    queryKey: ["llm-proxy", params],
    queryFn: () => getLLMProxy(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.projName && !!params.proxyId,
  });
}

export function useCreateLLMProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProxyResponse,
    unknown,
    { params: CreateLLMProxyPathParams; body: CreateLLMProxyRequest }
  >({
    action: { verb: 'create', target: 'llm proxy' },
    mutationFn: ({ params, body }) => createLLMProxy(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxies"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider-proxies"] });
    },
  });
}

export function useUpdateLLMProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProxyResponse,
    unknown,
    { params: UpdateLLMProxyPathParams; body: UpdateLLMProxyRequest }
  >({
    action: { verb: 'update', target: 'llm proxy' },
    mutationFn: ({ params, body }) => updateLLMProxy(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-proxies"] });
      queryClient.invalidateQueries({ queryKey: ["llm-proxy"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider-proxies"] });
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
      queryClient.invalidateQueries({ queryKey: ["llm-provider-proxies"] });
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

export function useGetLLMDeployment(params: GetLLMDeploymentPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMDeploymentResponse>({
    queryKey: ["llm-deployment", params],
    queryFn: () => getLLMDeployment(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.providerId && !!params.deploymentId,
  });
}

export function useCreateLLMDeployment() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMDeploymentResponse,
    unknown,
    { params: CreateLLMDeploymentPathParams; body: DeployLLMProviderRequest }
  >({
    action: { verb: 'deploy', target: 'llm provider' },
    mutationFn: ({ params, body }) =>
      createLLMDeployment(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-deployments"] });
    },
  });
}

export function useUndeployLLMProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    void,
    unknown,
    { params: UndeployLLMProviderPathParams; query: UndeployLLMProviderQuery }
  >({
    action: { verb: 'undeploy', target: 'llm provider' },
    mutationFn: ({ params, query }) => undeployLLMProvider(params, query, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-deployments"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider"] });
    },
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

export function useDeleteLLMDeployment() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteLLMDeploymentPathParams>({
    action: { verb: 'delete', target: 'llm deployment' },
    mutationFn: (params) => deleteLLMDeployment(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-deployments"] });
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
 * providers (a budget's API key consumer). A provider whose keys can't be listed (no API
 * key auth, or an error) contributes none.
 */
export function useListLLMProvidersAPIKeys(orgName: string | undefined, providerUuids: string[]) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  const results = useQueries({
    queries: providerUuids.map((providerId) => ({
      queryKey: ["llm-provider-api-keys", orgName, providerId],
      queryFn: () => listLLMProviderAPIKeys({ orgName, providerId }, getToken),
      enabled: gatewayPresent && !!orgName && !!providerId,
      retry: false,
    })),
  });
  return {
    keys: results.flatMap((r, i) =>
      (r.data?.keys ?? []).map((key) => ({ providerId: providerUuids[i], key })),
    ),
    isLoading: results.some((r) => r.isLoading),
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
  const { getToken } = useAuthHooks();
  return useApiQuery<ListAPIKeysResponse>({
    queryKey: ["llm-proxy-api-keys", params.orgName, params.projName, params.proxyId],
    queryFn: () => listLLMProxyAPIKeys(params, getToken),
    enabled: gatewayPresent && !!(params.orgName && params.projName && params.proxyId),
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
