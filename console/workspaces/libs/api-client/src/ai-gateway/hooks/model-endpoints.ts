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
  CreateModelEndpointPathParams,
  DeleteModelEndpointPathParams,
  GetModelEndpointPathParams,
  ListAPIKeysResponse,
  ListModelEndpointAPIKeysPathParams,
  ListModelEndpointsPathParams,
  ListModelEndpointsQuery,
  ModelEndpointDocument,
  ModelEndpointListResponse,
  RevokeModelEndpointAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateModelEndpointAPIKeyPathParams,
  UpdateModelEndpointPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { POLL_INTERVAL } from "../../shared/utils";
import {
  createModelEndpoint,
  createModelEndpointAPIKey,
  deleteModelEndpoint,
  getModelEndpoint,
  listModelEndpointAPIKeys,
  listModelEndpoints,
  revokeModelEndpointAPIKey,
  rotateModelEndpointAPIKey,
  updateModelEndpoint,
} from "../apis/model-endpoints";
import { modelErrorOptions, placementRefetchInterval, type ModelMutationOptions } from "./models";

export function useListModelEndpoints(
  params: ListModelEndpointsPathParams,
  query?: ListModelEndpointsQuery,
  options: { enabled?: boolean } = {},
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelEndpointListResponse>({
    queryKey: ["model-endpoints", params, query],
    queryFn: () => listModelEndpoints(params, query, getToken),
    enabled: gatewayPresent && (options.enabled ?? true) && !!params.orgName,
    refetchInterval: (q) =>
      q.state.data?.list.some((e) => placementRefetchInterval(e.status) !== false)
        ? POLL_INTERVAL
        : false,
  });
}

export function useGetModelEndpoint(params: GetModelEndpointPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelEndpointDocument>({
    queryKey: ["model-endpoints", "detail", params],
    queryFn: () => getModelEndpoint(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.endpointId,
    refetchInterval: (q) => placementRefetchInterval(q.state.data?.status),
  });
}

export function useCreateModelEndpoint(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    ModelEndpointDocument,
    unknown,
    { params: CreateModelEndpointPathParams; body: ModelEndpointDocument }
  >({
    action: { verb: "create", target: "model endpoint" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => createModelEndpoint(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
    },
  });
}

export function useUpdateModelEndpoint(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    ModelEndpointDocument,
    unknown,
    { params: UpdateModelEndpointPathParams; body: ModelEndpointDocument; force?: boolean }
  >({
    action: { verb: "update", target: "model endpoint" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body, force }) =>
      updateModelEndpoint(params, body, force ? { force } : undefined, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
      // Models report where they are served; bindings carry the endpoint's URL.
      queryClient.invalidateQueries({ queryKey: ["models"] });
      queryClient.invalidateQueries({ queryKey: ["model-consumers"] });
    },
  });
}

export function useDeleteModelEndpoint(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteModelEndpointPathParams>({
    action: { verb: "delete", target: "model endpoint" },
    ...modelErrorOptions(options),
    mutationFn: (params) => deleteModelEndpoint(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
      queryClient.invalidateQueries({ queryKey: ["models"] });
    },
  });
}

// Model endpoint API keys (need model:api_key_manage; gate with `enabled`).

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
