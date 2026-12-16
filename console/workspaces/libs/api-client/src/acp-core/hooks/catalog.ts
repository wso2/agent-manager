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

import { useAuthHooks } from "@agent-management-platform/auth";
import { useApiQuery } from "../../shared/react-query-notifications";
import {
  listAllCatalogLLMProviders,
  listCatalogLLMProviders,
  type ListCatalogLLMProvidersParams,
  type ListCatalogLLMProvidersQuery,
  type ListCatalogLLMProvidersResponse,
} from "../apis/catalog";

export function useListCatalogLLMProviders(
  params: ListCatalogLLMProvidersParams,
  query?: ListCatalogLLMProvidersQuery,
  options?: { enabled?: boolean },
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ListCatalogLLMProvidersResponse>({
    queryKey: ["catalog", "llm-providers", params, query],
    queryFn: () => listCatalogLLMProviders(params, query, getToken),
    enabled: !!params.orgName && (options?.enabled ?? true),
  });
}

/** Every LLM provider in the catalog, all pages read; see listAllCatalogLLMProviders. */
export function useListAllCatalogLLMProviders(
  params: ListCatalogLLMProvidersParams,
  query?: Omit<ListCatalogLLMProvidersQuery, "limit" | "offset">,
  options?: { enabled?: boolean },
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ListCatalogLLMProvidersResponse>({
    queryKey: ["catalog", "llm-providers", params, query, "all"],
    queryFn: () => listAllCatalogLLMProviders(params, query, getToken),
    enabled: !!params.orgName && (options?.enabled ?? true),
  });
}
