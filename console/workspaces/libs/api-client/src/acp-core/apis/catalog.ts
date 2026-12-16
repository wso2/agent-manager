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
  CatalogLLMProviderListWire,
  ListCatalogLLMProvidersParams,
  ListCatalogLLMProvidersQuery,
  ListCatalogLLMProvidersResponse,
} from "@agent-management-platform/types";
import { httpGET, SERVICE_BASE } from "../../shared/utils";
import { readAllPages } from "../../shared/pagination";

export type {
  CatalogLLMProviderEntry,
  ListCatalogLLMProvidersParams,
  ListCatalogLLMProvidersQuery,
  ListCatalogLLMProvidersResponse,
} from "@agent-management-platform/types";

export async function listCatalogLLMProviders(
  _params: ListCatalogLLMProvidersParams,
  query?: ListCatalogLLMProvidersQuery,
  getToken?: () => Promise<string>,
): Promise<ListCatalogLLMProvidersResponse> {
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {
    kind: "LlmProvider",
  };
  if (query?.limit !== undefined) {
    searchParams.limit = String(query.limit);
  }
  if (query?.offset !== undefined) {
    searchParams.offset = String(query.offset);
  }
  if (query?.environmentId !== undefined) {
    searchParams.environmentId = query.environmentId;
  }
  if (query?.gatewayHosting !== undefined) {
    searchParams.gatewayHosting = query.gatewayHosting;
  }

  const res = await httpGET(`${SERVICE_BASE}/catalog`, {
    token,
    searchParams,
  });
  if (!res.ok) throw await res.json();
  return fromCatalogList(await res.json());
}

/**
 * Lists every LLM provider in the catalog, reading it page by page, so that filtering
 * and search on the client see all of it, not the first page.
 */
export async function listAllCatalogLLMProviders(
  params: ListCatalogLLMProvidersParams,
  query?: Omit<ListCatalogLLMProvidersQuery, "limit" | "offset">,
  getToken?: () => Promise<string>,
): Promise<ListCatalogLLMProvidersResponse> {
  const entries = await readAllPages(async (limit, offset) => {
    const page = await listCatalogLLMProviders(params, { ...query, limit, offset }, getToken);
    return { items: page.entries, total: page.total };
  });
  return { entries, total: entries.length, limit: entries.length, offset: 0 };
}

// The UI reads the flat page shape, so the list envelope is unwrapped here.
function fromCatalogList(wire: CatalogLLMProviderListWire): ListCatalogLLMProvidersResponse {
  const list = wire.list ?? [];
  return {
    entries: list,
    total: wire.pagination?.total ?? list.length,
    limit: wire.pagination?.limit ?? list.length,
    offset: wire.pagination?.offset ?? 0,
  };
}
