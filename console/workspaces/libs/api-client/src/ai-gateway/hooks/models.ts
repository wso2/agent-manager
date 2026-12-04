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
  CreateModelAPIKeyPathParams,
  CreateModelPathParams,
  DeleteModelPathParams,
  GetModelPathParams,
  ListAPIKeysResponse,
  ListModelAPIKeysPathParams,
  ListModelConsumersPathParams,
  ListModelsPathParams,
  ListModelsQuery,
  ModelConsumerListResponse,
  ModelDocument,
  ModelListResponse,
  ModelResourceStatus,
  RevokeModelAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateModelAPIKeyPathParams,
  UpdateModelPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { POLL_INTERVAL } from "../../shared/utils";
import {
  createModel,
  createModelAPIKey,
  deleteModel,
  getModel,
  listModelAPIKeys,
  listModelConsumers,
  listModels,
  modelErrorFromError,
  revokeModelAPIKey,
  rotateModelAPIKey,
  updateModel,
} from "../apis/models";

/**
 * Refusals a Model or endpoint page shows in its own dialog (the bound agents,
 * or the Models an endpoint change affects) rather than as a snackbar.
 */
export const MODEL_DIALOG_REFUSAL_CODES: readonly string[] = [
  "MODEL_IN_USE",
  "MODEL_ENDPOINT_IN_USE",
  "MODEL_ENDPOINT_UNSERVABLE",
];

/** Options of the Model and endpoint mutation hooks. */
export interface ModelMutationOptions {
  /** False turns off the error snackbar for every failure. */
  showError?: boolean;
  /**
   * Refusal codes (the 409 body's `code`) the caller renders itself, e.g.
   * MODEL_DIALOG_REFUSAL_CODES; those skip the snackbar, others still show.
   * Read the body with modelErrorFromError(error).
   */
  quietCodes?: readonly string[];
}

/** The useApiMutation error options for ModelMutationOptions. */
export function modelErrorOptions(options: ModelMutationOptions = {}) {
  const { showError = true, quietCodes } = options;
  return {
    showError,
    shouldShowError: (error: unknown) => {
      const code = modelErrorFromError(error)?.code;
      return !(code && quietCodes?.includes(code));
    },
  };
}

/** Re-poll while a deploy or undeploy is in flight on any gateway. */
export function placementRefetchInterval(
  status: ModelResourceStatus | undefined,
): number | false {
  const inFlight = status?.gateways?.some(
    (g) => g.status === "DEPLOYING" || g.status === "UNDEPLOYING",
  );
  return inFlight ? POLL_INTERVAL : false;
}

export function useListModels(
  params: ListModelsPathParams,
  query?: ListModelsQuery,
  options: { enabled?: boolean } = {},
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelListResponse>({
    queryKey: ["models", params, query],
    queryFn: () => listModels(params, query, getToken),
    enabled: gatewayPresent && (options.enabled ?? true) && !!params.orgName,
    refetchInterval: (q) =>
      q.state.data?.list.some((m) => placementRefetchInterval(m.status) !== false)
        ? POLL_INTERVAL
        : false,
  });
}

export function useGetModel(params: GetModelPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelDocument>({
    queryKey: ["models", "detail", params],
    queryFn: () => getModel(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.modelId,
    refetchInterval: (q) => placementRefetchInterval(q.state.data?.status),
  });
}

export function useListModelConsumers(
  params: ListModelConsumersPathParams,
  options: { enabled?: boolean } = {},
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelConsumerListResponse>({
    queryKey: ["model-consumers", params],
    queryFn: () => listModelConsumers(params, getToken),
    enabled: gatewayPresent && (options.enabled ?? true) && !!params.orgName && !!params.modelId,
  });
}

export function useCreateModel(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    ModelDocument,
    unknown,
    { params: CreateModelPathParams; body: ModelDocument }
  >({
    action: { verb: "create", target: "model" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => createModel(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["models"] });
      // Endpoints count the Models that name them.
      queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
      // A placement deploys any Models-only provider the Model targets.
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
    },
  });
}

export function useUpdateModel(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    ModelDocument,
    unknown,
    { params: UpdateModelPathParams; body: ModelDocument; force?: boolean }
  >({
    action: { verb: "update", target: "model" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body, force }) =>
      updateModel(params, body, force ? { force } : undefined, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["models"] });
      queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
      queryClient.invalidateQueries({ queryKey: ["model-consumers"] });
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
    },
  });
}

export function useDeleteModel(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteModelPathParams>({
    action: { verb: "delete", target: "model" },
    ...modelErrorOptions(options),
    mutationFn: (params) => deleteModel(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["models"] });
      queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
      queryClient.invalidateQueries({ queryKey: ["model-consumers"] });
      queryClient.invalidateQueries({ queryKey: ["model-api-keys"] });
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
    },
  });
}

// Model API keys (need models.api-key-manage; gate with `enabled`).

export function useListModelAPIKeys(
  params: ListModelAPIKeysPathParams,
  options: { enabled?: boolean } = {},
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ListAPIKeysResponse>({
    queryKey: ["model-api-keys", params],
    queryFn: () => listModelAPIKeys(params, getToken),
    enabled: gatewayPresent && (options.enabled ?? true) && !!params.orgName && !!params.modelId,
  });
}

export function useCreateModelAPIKey(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    CreateLLMAPIKeyResponse,
    unknown,
    { params: CreateModelAPIKeyPathParams; body: CreateLLMAPIKeyRequest }
  >({
    action: { verb: "generate", target: "model api key" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => createModelAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-api-keys"] });
    },
  });
}

export function useRotateModelAPIKey(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    RotateLLMAPIKeyResponse,
    unknown,
    { params: RotateModelAPIKeyPathParams; body: RotateLLMAPIKeyRequest }
  >({
    action: { verb: "rotate", target: "model api key" },
    ...modelErrorOptions(options),
    mutationFn: ({ params, body }) => rotateModelAPIKey(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-api-keys"] });
    },
  });
}

export function useRevokeModelAPIKey(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, RevokeModelAPIKeyPathParams>({
    action: { verb: "revoke", target: "model api key" },
    ...modelErrorOptions(options),
    mutationFn: (params) => revokeModelAPIKey(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["model-api-keys"] });
    },
  });
}
