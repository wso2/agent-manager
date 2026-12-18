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
  CreateModelPathParams,
  DeleteModelPathParams,
  GetModelPathParams,
  ListModelsPathParams,
  ListModelsQuery,
  ModelDocument,
  ModelListResponse,
  UpdateModelPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import {
  createModel,
  deleteModel,
  detachModel,
  getModel,
  listAllModels,
  listModels,
  updateModel,
} from "../apis/models";
import { modelErrorOptions, type ModelMutationOptions } from "../../shared/model-errors";

export function useListModels(
  params: ListModelsPathParams,
  query?: ListModelsQuery,
  options: { enabled?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelListResponse>({
    queryKey: ["models", params, query],
    queryFn: () => listModels(params, query, getToken),
    enabled: (options.enabled ?? true) && !!params.orgName,
  });
}

/** Every Model the filters match, for pages that show or check the whole list. */
export function useListAllModels(
  params: ListModelsPathParams,
  filters?: Omit<ListModelsQuery, "limit" | "offset">,
  options: { enabled?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelListResponse>({
    queryKey: ["models", "all", params, filters],
    queryFn: () => listAllModels(params, filters, getToken),
    enabled: (options.enabled ?? true) && !!params.orgName,
  });
}

export function useGetModel(params: GetModelPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ModelDocument>({
    queryKey: ["models", "detail", params],
    queryFn: () => getModel(params, getToken),
    enabled: !!params.orgName && !!params.modelId,
  });
}

/** What a Model write changes besides the Model: endpoints count it, and gateways serve it. */
function invalidateAfterModelWrite(queryClient: ReturnType<typeof useQueryClient>) {
  queryClient.invalidateQueries({ queryKey: ["models"] });
  queryClient.invalidateQueries({ queryKey: ["model-endpoints"] });
  queryClient.invalidateQueries({ queryKey: ["model-gateway-config"] });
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
    onSuccess: () => invalidateAfterModelWrite(queryClient),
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
    onSuccess: () => invalidateAfterModelWrite(queryClient),
  });
}

export function useDeleteModel(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteModelPathParams>({
    action: { verb: "delete", target: "model" },
    ...modelErrorOptions(options),
    mutationFn: (params) => deleteModel(params, getToken),
    onSuccess: () => invalidateAfterModelWrite(queryClient),
  });
}

/** Ends a module's management of a Model it manages, so it can be changed or deleted here. */
export function useDetachModel() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<ModelDocument, unknown, DeleteModelPathParams>({
    action: { verb: "detach", target: "model" },
    mutationFn: (params) => detachModel(params, getToken),
    onSuccess: () => invalidateAfterModelWrite(queryClient),
  });
}
