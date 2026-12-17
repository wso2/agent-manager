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
import { useApiMutation, useApiQueries, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { isModuleDisabledError, POLL_INTERVAL, transitionRefetchInterval } from "../../shared/utils";
import type {
  CreateLLMAPIKeyRequest,
  CreateLLMAPIKeyResponse,
  CreateLLMProviderAPIKeyPathParams,
  GetLLMProviderTemplatePathParams,
  ListAPIKeysResponse,
  ListLLMDeploymentsPathParams,
  ListLLMProviderAPIKeysPathParams,
  ListLLMProviderConsumersPathParams,
  LLMDeploymentListResponse,
  LLMDeploymentResponse,
  LLMProviderConsumerListResponse,
  LLMProviderGatewayConfig,
  LLMProviderGatewayConfigPathParams,
  LLMProviderTemplateGatewayConfig,
  RestoreLLMDeploymentPathParams,
  RestoreLLMDeploymentQuery,
  RevokeLLMProviderAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateLLMProviderAPIKeyPathParams,
} from "@agent-management-platform/types";
import {
  createLLMProviderAPIKey,
  getLLMProviderGatewayConfig,
  getLLMProviderTemplateGatewayConfig,
  listLLMDeployments,
  listLLMProviderAPIKeys,
  listLLMProviderConsumers,
  restoreLLMDeployment,
  revokeLLMProviderAPIKey,
  rotateLLMProviderAPIKey,
  updateLLMProviderGatewayConfig,
  updateLLMProviderTemplateGatewayConfig,
} from "../apis/llm-provider-gateway";

// Gateway config

export function useGetLLMProviderGatewayConfig(params: LLMProviderGatewayConfigPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderGatewayConfig>({
    queryKey: ["llm-provider-gateway-config", params],
    queryFn: () => getLLMProviderGatewayConfig(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.providerId,
  });
}

/**
 * Replaces the provider's gateway settings (a setting left out returns to its default), so
 * send the whole config. Leave `gateways` out to keep the placement.
 */
export function useUpdateLLMProviderGatewayConfig() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProviderGatewayConfig,
    unknown,
    { params: LLMProviderGatewayConfigPathParams; body: LLMProviderGatewayConfig }
  >({
    action: { verb: 'update', target: 'llm provider gateway settings' },
    mutationFn: ({ params, body }) => updateLLMProviderGatewayConfig(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider-gateway-config"] });
      // A placement change deploys or undeploys; invoke URLs derived from
      // ["llm-deployments"] must refetch or they go stale.
      queryClient.invalidateQueries({ queryKey: ["llm-deployments"] });
      queryClient.invalidateQueries({ queryKey: ["catalog", "llm-providers"] });
    },
  });
}

// Template gateway config

/** Where the AI Gateway reads token counts and model names for providers on a template. */
export function useGetLLMProviderTemplateGatewayConfig(params: GetLLMProviderTemplatePathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderTemplateGatewayConfig>({
    queryKey: ["llm-provider-template-gateway-config", params],
    queryFn: () => getLLMProviderTemplateGatewayConfig(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.templateId,
  });
}

/** Replaces a template's gateway settings: a mapping left out is cleared. */
export function useUpdateLLMProviderTemplateGatewayConfig() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    LLMProviderTemplateGatewayConfig,
    unknown,
    { params: GetLLMProviderTemplatePathParams; body: LLMProviderTemplateGatewayConfig }
  >({
    action: { verb: "update", target: "llm provider template gateway settings" },
    mutationFn: ({ params, body }) =>
      updateLLMProviderTemplateGatewayConfig(params, body, getToken),
    onSuccess: (saved, { params }) => {
      queryClient.setQueryData(["llm-provider-template-gateway-config", params], saved);
      queryClient.invalidateQueries({ queryKey: ["llm-provider-template-gateway-config"] });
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
      queryClient.invalidateQueries({ queryKey: ["llm-provider-gateway-config"] });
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
 * none; `failed` says so, except for one the user may not list (403), or whose module is off,
 * which is just empty.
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
        failed: errors.some((e) => e.status !== 403 && !isModuleDisabledError(e)),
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

/**
 * The gateway configuration of each provider in `providerIds` (handles), for the organization's
 * Credentials page. Shares the cache of useGetLLMProviderGatewayConfig.
 */
export function useLLMProvidersGatewayConfigs(orgName: string | undefined, providerIds: string[]) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  const configs = useApiQueries(
    providerIds.map((providerId) => ({
      queryKey: ["llm-provider-gateway-config", { orgName, providerId }],
      queryFn: () => getLLMProviderGatewayConfig({ orgName, providerId }, getToken),
      enabled: gatewayPresent && !!orgName,
    })),
  );
  return {
    configs: new Map(configs.map((c, i) => [providerIds[i], c.data])),
    isLoading: configs.some((c) => c.isLoading),
    isError: configs.some((c) => c.isError),
  };
}

/**
 * The API keys of each provider in `providerIds` (handles), for the organization's Credentials
 * page. Shares the cache of useListLLMProviderAPIKeys, so its mutations refresh it.
 */
export function useLLMProvidersAPIKeys(orgName: string | undefined, providerIds: string[]) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  const keys = useApiQueries(
    providerIds.map((providerId) => ({
      queryKey: ["llm-provider-api-keys", orgName, providerId],
      queryFn: () => listLLMProviderAPIKeys({ orgName, providerId }, getToken),
      enabled: gatewayPresent && !!orgName,
    })),
  );
  return {
    keys: keys.flatMap((k, i) =>
      (k.data?.keys ?? []).map((key) => ({ ...key, providerId: providerIds[i] })),
    ),
    isLoading: keys.some((k) => k.isLoading),
    isError: keys.some((k) => k.isError),
  };
}

/** A unique name for a new API key on the provider with the given handle. */
export function llmProviderAPIKeyName(providerHandle: string): string {
  return `provider-${providerHandle}-${Math.random().toString(36).slice(2, 10)}`;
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
      queryClient.invalidateQueries({ queryKey: ["llm-provider-api-keys"] });
    },
  });
}
