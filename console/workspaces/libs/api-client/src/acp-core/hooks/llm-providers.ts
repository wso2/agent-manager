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
import { modelErrorOptions, type ModelMutationOptions } from "../../shared/model-errors";
import type {
  CreateLLMProviderPathParams,
  CreateLLMProviderRequest,
  DeleteLLMProviderPathParams,
  GetLLMProviderPathParams,
  ListLLMProvidersPathParams,
  LLMProviderListResponse,
  LLMProviderResponse,
  UpdateLLMProviderPathParams,
  UpdateLLMProviderRequest,
} from "@agent-management-platform/types";
import {
  createLLMProvider,
  deleteLLMProvider,
  detachLLMProvider,
  documentFromCreateRequest,
  documentFromUpdateRequest,
  getLLMProvider,
  listAllLLMProviders,
  listLLMProviders,
  providerFromDocument,
  providerListFromDocuments,
  updateLLMProvider,
} from "../apis/llm-providers";

interface PaginationQuery {
  limit?: number;
  offset?: number;
}

// Providers

export function useListLLMProviders(
  params: ListLLMProvidersPathParams,
  query?: PaginationQuery,
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderListResponse>({
    queryKey: ["llm-providers", params, query],
    queryFn: async () =>
      providerListFromDocuments(await listLLMProviders(params, query, getToken)),
    enabled: !!params.orgName,
  });
}

/** Lists every LLM provider in an org, for pickers that must offer all of them. */
export function useListAllLLMProviders(params: ListLLMProvidersPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderListResponse>({
    queryKey: ["llm-providers", "all", params],
    queryFn: async () => providerListFromDocuments(await listAllLLMProviders(params, getToken)),
    enabled: !!params.orgName,
  });
}

export function useGetLLMProvider(params: GetLLMProviderPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderResponse>({
    queryKey: ["llm-provider", params],
    queryFn: async () => providerFromDocument(await getLLMProvider(params, getToken)),
    enabled: !!params.orgName && !!params.providerId,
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
      // A gateway deploys the provider with its current upstream, so an update
      // redeploys it wherever it is placed.
      queryClient.invalidateQueries({ queryKey: ["llm-deployments"] });
    },
  });
}

/**
 * Pass quietCodes: ["LLM_PROVIDER_USED_BY_MODELS"] to explain a delete refused because Models
 * target the provider in place of the snackbar.
 */
export function useDeleteLLMProvider(options?: ModelMutationOptions) {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteLLMProviderPathParams>({
    action: { verb: 'delete', target: 'llm provider' },
    ...modelErrorOptions(options),
    mutationFn: (params) => deleteLLMProvider(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
    },
  });
}

/** Ends a module's management of a resource it manages, for an administrator. */
export function useDetachLLMProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<LLMProviderResponse, unknown, DeleteLLMProviderPathParams>({
    action: { verb: "detach", target: "llm provider" },
    mutationFn: (params) => detachLLMProvider(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-providers"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider"] });
    },
  });
}
