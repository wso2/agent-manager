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

import type {
  CreateLLMProviderPathParams,
  CreateLLMProviderRequest,
  DeleteLLMProviderPathParams,
  GetLLMProviderPathParams,
  LLMProviderDocument,
  LLMProviderDocumentList,
  LLMProviderListResponse,
  LLMProviderResponse,
  LLMProviderSpec,
  ListLLMProvidersPathParams,
  UpdateLLMProviderPathParams,
  UpdateLLMProviderRequest,
} from "@agent-management-platform/types";
import { encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, SERVICE_BASE } from "../../shared/utils";
import { readAllPages } from "../../shared/pagination";

const PROVIDERS = `${SERVICE_BASE}/llm-providers`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1";
const KIND = "LlmProvider";

interface PaginationQuery {
  limit?: number;
  offset?: number;
}

export async function listLLMProviders(
  _params: ListLLMProvidersPathParams,
  query?: PaginationQuery,
  getToken?: () => Promise<string>,
): Promise<LLMProviderDocumentList> {
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {};
  if (query?.limit !== undefined) {
    searchParams.limit = String(query.limit);
  }
  if (query?.offset !== undefined) {
    searchParams.offset = String(query.offset);
  }

  const res = await httpGET(PROVIDERS, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Lists every LLM provider in an org, reading the list page by page. */
export async function listAllLLMProviders(
  params: ListLLMProvidersPathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderDocumentList> {
  let first: LLMProviderDocumentList | undefined;
  const list = await readAllPages(async (limit, offset) => {
    const page = await listLLMProviders(params, { limit, offset }, getToken);
    first ??= page;
    return { items: page.list, total: page.pagination?.total };
  });
  return {
    ...first,
    count: list.length,
    list,
    pagination: { limit: list.length, offset: 0, total: list.length },
  };
}

export async function createLLMProvider(
  _params: CreateLLMProviderPathParams,
  body: LLMProviderDocument,
  getToken?: () => Promise<string>,
): Promise<LLMProviderDocument> {
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(PROVIDERS, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getLLMProvider(
  params: GetLLMProviderPathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderDocument> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${PROVIDERS}/${id}`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function updateLLMProvider(
  params: UpdateLLMProviderPathParams,
  body: LLMProviderDocument,
  getToken?: () => Promise<string>,
): Promise<LLMProviderDocument> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(`${PROVIDERS}/${id}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteLLMProvider(
  params: DeleteLLMProviderPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpDELETE(`${PROVIDERS}/${id}`, { token });
  if (!res.ok) throw await res.json();
}

/** Ends a module's management of the provider: it stays, as one users may change or delete. */
export async function releaseLLMProvider(
  params: DeleteLLMProviderPathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderResponse> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(`${PROVIDERS}/${id}/release`, {}, { token });
  if (!res.ok) throw await res.json();
  return providerFromDocument((await res.json()) as LLMProviderDocument);
}

// The UI works on a flat provider; these convert it to and from the document the API serves.

export function providerFromDocument(doc: LLMProviderDocument): LLMProviderResponse {
  const { metadata, spec } = doc;
  return {
    uuid: metadata.uid ?? "",
    id: metadata.name,
    name: spec.displayName,
    template: spec.template,
    upstream: spec.upstream,
    description: spec.description,
    openapi: spec.openapi,
    modelProviders: spec.modelProviders,
    createdBy: doc.status?.createdBy,
    createdAt: metadata.creationTimestamp,
    updatedAt: doc.status?.updateTimestamp,
    managed: doc.status?.managed,
  };
}

export function providerListFromDocuments(list: LLMProviderDocumentList): LLMProviderListResponse {
  const providers = list.list.map(providerFromDocument);
  return {
    providers,
    total: list.pagination?.total ?? providers.length,
    limit: list.pagination?.limit ?? providers.length,
    offset: list.pagination?.offset ?? 0,
  };
}

export function documentFromCreateRequest(body: CreateLLMProviderRequest): LLMProviderDocument {
  return documentFromUpdateRequest(body.id, body);
}

/**
 * A PUT replaces the spec, so the whole provider is sent (the edit pages spread the fetched
 * provider into the body). Spelled out: the flat record fields never reach the spec.
 */
export function documentFromUpdateRequest(
  handle: string,
  body: UpdateLLMProviderRequest,
): LLMProviderDocument {
  const spec: LLMProviderSpec = {
    displayName: body.name ?? "",
    description: body.description,
    template: body.template ?? "",
    upstream: body.upstream ?? {},
    openapi: body.openapi,
    modelProviders: body.modelProviders,
  };
  return {
    apiVersion: API_VERSION,
    kind: KIND,
    metadata: { name: handle },
    spec,
  };
}
