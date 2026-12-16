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
  CreateModelEndpointPathParams,
  DeleteModelEndpointPathParams,
  GetModelEndpointPathParams,
  ListModelEndpointsPathParams,
  ListModelEndpointsQuery,
  ModelEndpointDocument,
  ModelEndpointListResponse,
  UpdateModelEndpointPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import {
  createModelEndpoint,
  deleteModelEndpoint,
  getModelEndpoint,
  listAllModelEndpoints,
  listModelEndpoints,
  updateModelEndpoint,
} from "../apis/model-endpoints";
import { modelErrorOptions, type ModelMutationOptions } from "../../shared/model-errors";

export function useListModelEndpoints(
  params: ListModelEndpointsPathParams,
  query?: ListModelEndpointsQuery,
  options: { enabled?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelEndpointListResponse>({
    queryKey: ["model-endpoints", params, query],
    queryFn: () => listModelEndpoints(params, query, getToken),
    enabled: (options.enabled ?? true) && !!params.orgName,
  });
}

/** Every model endpoint, for pages that show or check the whole list. */
export function useListAllModelEndpoints(
  params: ListModelEndpointsPathParams,
  options: { enabled?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelEndpointListResponse>({
    queryKey: ["model-endpoints", "all", params],
    queryFn: () => listAllModelEndpoints(params, getToken),
    enabled: (options.enabled ?? true) && !!params.orgName,
  });
}

export function useGetModelEndpoint(params: GetModelEndpointPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelEndpointDocument>({
    queryKey: ["model-endpoints", "detail", params],
    queryFn: () => getModelEndpoint(params, getToken),
    enabled: !!params.orgName && !!params.endpointId,
  });
}

/** What an endpoint write changes besides the endpoint: Models name it, gateways serve it. */
function invalidateAfterEndpointWrite(queryClient: ReturnType<typeof useQueryClient>) {
  queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
  queryClient.invalidateQueries({ queryKey: ["models"] });
  queryClient.invalidateQueries({ queryKey: ["model-endpoint-gateway-config"] });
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
    onSuccess: () => invalidateAfterEndpointWrite(queryClient),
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
    onSuccess: () => invalidateAfterEndpointWrite(queryClient),
  });
}

export function useDeleteModelEndpoint(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteModelEndpointPathParams>({
    action: { verb: "delete", target: "model endpoint" },
    ...modelErrorOptions(options),
    mutationFn: (params) => deleteModelEndpoint(params, getToken),
    onSuccess: () => invalidateAfterEndpointWrite(queryClient),
  });
}
