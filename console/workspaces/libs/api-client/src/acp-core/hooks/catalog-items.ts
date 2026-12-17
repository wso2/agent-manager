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
import type {
  CatalogAgent,
  CatalogItemListResponse,
  GetCatalogAgentPathParams,
  ListCatalogItemsPathParams,
} from "@agent-management-platform/types";
import { getCatalogAgent, listAllCatalogItems } from "../apis/catalog-items";
import { useApiQuery } from "../../shared/react-query-notifications";

/** Every item of the organization's catalog; the page searches and filters them. */
export function useListAllCatalogItems(params: ListCatalogItemsPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<CatalogItemListResponse>({
    queryKey: ["catalog-items", params, "all"],
    queryFn: () => listAllCatalogItems(params, getToken),
    enabled: !!params.orgName,
  });
}

/** An agent's catalog entry. */
export function useGetCatalogAgent(params: GetCatalogAgentPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<CatalogAgent>({
    queryKey: ["catalog-items", "agent", params],
    queryFn: () => getCatalogAgent(params, getToken),
    enabled: !!params.orgName && !!params.projName && !!params.agentName,
  });
}
