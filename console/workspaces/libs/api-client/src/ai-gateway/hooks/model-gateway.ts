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
import type {
  CreateLLMAPIKeyRequest,
  CreateLLMAPIKeyResponse,
  CreateModelEndpointAPIKeyPathParams,
  ListAPIKeysResponse,
  ListModelEndpointAPIKeysPathParams,
  ModelEndpointGatewayConfig,
  ModelEndpointPathParams,
  ModelGatewayConfig,
  ModelGatewayStatus,
  ModelPathParams,
  RevokeModelEndpointAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateModelEndpointAPIKeyPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQueries, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { POLL_INTERVAL } from "../../shared/utils";
import { modelErrorOptions, type ModelMutationOptions } from "../../shared/model-errors";
import {
  createModelEndpointAPIKey,
  getModelEndpointGatewayConfig,
  getModelGatewayConfig,
  listModelEndpointAPIKeys,
  revokeModelEndpointAPIKey,
  rotateModelEndpointAPIKey,
  updateModelEndpointGatewayConfig,
  updateModelGatewayConfig,
} from "../apis/model-gateway";

/** Re-poll while a deploy or undeploy is in flight on any gateway. */
export function placementRefetchInterval(
  deployments: ModelGatewayStatus[] | undefined,
): number | false {
  const inFlight = deployments?.some((g) => g.status === "DEPLOYING" || g.status === "UNDEPLOYING");
  return inFlight ? POLL_INTERVAL : false;
}

// Models

export function useGetModelGatewayConfig(params: ModelPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelGatewayConfig>({
    queryKey: ["model-gateway-config", params],
    queryFn: () => getModelGatewayConfig(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.modelId,
    refetchInterval: (q) => placementRefetchInterval(q.state.data?.deployments),
  });
}

/**
 * The gateway settings of each Model in `modelIds` (handles); shares useGetModelGatewayConfig's
 * cache.
 */
export function useModelsGatewayConfigs(orgName: string | undefined, modelIds: string[]) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  const configs = useApiQueries(
    modelIds.map((modelId) => ({
      queryKey: ["model-gateway-config", { orgName, modelId }],
      queryFn: () => getModelGatewayConfig({ orgName, modelId }, getToken),
      enabled: gatewayPresent && !!orgName,
    })),
  );
  return {
    configs: new Map(configs.map((c, i) => [modelIds[i], c.data])),
    isLoading: configs.some((c) => c.isLoading),
    isError: configs.some((c) => c.isError),
  };
}

export function useUpdateModelGatewayConfig(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    ModelGatewayConfig,
    unknown,
    { params: ModelPathParams; body: ModelGatewayConfig }
  >({
    action: { verb: "update", target: "model gateway settings" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => updateModelGatewayConfig(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-gateway-config"] });
      // A placement deploys any Models-only provider the Model targets.
      queryClient.invalidateQueries({ queryKey: ["llm-provider-gateway-config"] });
    },
  });
}

// Model endpoints

export function useGetModelEndpointGatewayConfig(params: ModelEndpointPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelEndpointGatewayConfig>({
    queryKey: ["model-endpoint-gateway-config", params],
    queryFn: () => getModelEndpointGatewayConfig(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.endpointId,
    refetchInterval: (q) => placementRefetchInterval(q.state.data?.deployments),
  });
}

/** The gateway settings of each endpoint in `endpointIds` (handles). */
export function useModelEndpointsGatewayConfigs(
  orgName: string | undefined,
  endpointIds: string[],
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  const configs = useApiQueries(
    endpointIds.map((endpointId) => ({
      queryKey: ["model-endpoint-gateway-config", { orgName, endpointId }],
      queryFn: () => getModelEndpointGatewayConfig({ orgName, endpointId }, getToken),
      enabled: gatewayPresent && !!orgName,
    })),
  );
  return {
    configs: new Map(configs.map((c, i) => [endpointIds[i], c.data])),
    isLoading: configs.some((c) => c.isLoading),
    isError: configs.some((c) => c.isError),
  };
}

export function useUpdateModelEndpointGatewayConfig(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    ModelEndpointGatewayConfig,
    unknown,
    { params: ModelEndpointPathParams; body: ModelEndpointGatewayConfig }
  >({
    action: { verb: "update", target: "model endpoint gateway settings" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => updateModelEndpointGatewayConfig(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-endpoint-gateway-config"] });
      // Models report where they are served.
      queryClient.invalidateQueries({ queryKey: ["model-gateway-config"] });
    },
  });
}

// Model endpoint API keys

export function useListModelEndpointAPIKeys(
  params: ListModelEndpointAPIKeysPathParams,
  options: { enabled?: boolean } = {},
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ListAPIKeysResponse>({
    queryKey: ["model-endpoint-api-keys", params],
    queryFn: () => listModelEndpointAPIKeys(params, getToken),
    enabled: gatewayPresent && (options.enabled ?? true) && !!params.orgName && !!params.endpointId,
  });
}

export function useCreateModelEndpointAPIKey(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    CreateLLMAPIKeyResponse,
    unknown,
    { params: CreateModelEndpointAPIKeyPathParams; body: CreateLLMAPIKeyRequest }
  >({
    action: { verb: "generate", target: "model endpoint api key" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => createModelEndpointAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-endpoint-api-keys"] });
    },
  });
}

export function useRotateModelEndpointAPIKey(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    RotateLLMAPIKeyResponse,
    unknown,
    { params: RotateModelEndpointAPIKeyPathParams; body: RotateLLMAPIKeyRequest }
  >({
    action: { verb: "rotate", target: "model endpoint api key" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => rotateModelEndpointAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-endpoint-api-keys"] });
    },
  });
}

export function useRevokeModelEndpointAPIKey(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, RevokeModelEndpointAPIKeyPathParams>({
    action: { verb: "revoke", target: "model endpoint api key" },
    ...modelErrorOptions(options),
    mutationFn: (params) => revokeModelEndpointAPIKey(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-endpoint-api-keys"] });
    },
  });
}

// [agent-model-binding] Agents calling Models is held for the next cut. Uncomment to restore.
// export function useListModelConsumers(
//   params: ListModelConsumersPathParams,
//   options: { enabled?: boolean } = {},
// ) {
//   const gatewayPresent = useUIModulePresent("ai-gateway");
//   const { getToken } = useAuthHooks();
//   return useApiQuery<ModelConsumerListResponse>({
//     queryKey: ["model-consumers", params],
//     queryFn: () => listModelConsumers(params, getToken),
//     enabled: gatewayPresent && (options.enabled ?? true) && !!params.orgName && !!params.modelId,
//   });
// }
