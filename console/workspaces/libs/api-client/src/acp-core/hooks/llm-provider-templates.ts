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
import type {
  CreateLLMProviderTemplatePathParams,
  CreateLLMProviderTemplateRequest,
  DeleteLLMProviderTemplatePathParams,
  GetLLMProviderTemplatePathParams,
  ListLLMProviderTemplatesPathParams,
  LLMProviderTemplateListResponse,
  LLMProviderTemplateResponse,
  UpdateLLMProviderTemplatePathParams,
} from "@agent-management-platform/types";
import {
  createLLMProviderTemplate,
  deleteLLMProviderTemplate,
  releaseLLMProviderTemplate,
  getLLMProviderTemplate,
  listLLMProviderTemplates,
  templateDocumentFromRequest,
  templateFromDocument,
  templateListFromDocuments,
  updateLLMProviderTemplate,
} from "../apis/llm-provider-templates";

interface PaginationQuery {
  limit?: number;
  offset?: number;
}

// Templates

export function useListLLMProviderTemplates(
  params: ListLLMProviderTemplatesPathParams,
  query?: PaginationQuery,
  options?: { enabled?: boolean },
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderTemplateListResponse>({
    queryKey: ["llm-provider-templates", params, query],
    queryFn: async () =>
      templateListFromDocuments(await listLLMProviderTemplates(params, query, getToken)),
    enabled: !!params.orgName && (options?.enabled ?? true),
  });
}

export function useGetLLMProviderTemplate(params: GetLLMProviderTemplatePathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<LLMProviderTemplateResponse>({
    queryKey: ["llm-provider-template", params],
    queryFn: async () => templateFromDocument(await getLLMProviderTemplate(params, getToken)),
    enabled: !!params.orgName && !!params.templateId,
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

/** Ends a module's management of a resource it manages, for an administrator. */
export function useReleaseLLMProviderTemplate() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<LLMProviderTemplateResponse, unknown, DeleteLLMProviderTemplatePathParams>({
    action: { verb: "release", target: "llm provider template" },
    mutationFn: (params) => releaseLLMProviderTemplate(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["llm-provider-templates"] });
      queryClient.invalidateQueries({ queryKey: ["llm-provider-template"] });
    },
  });
}
