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
  CatalogAgent,
  CatalogItemListResponse,
  GetCatalogAgentPathParams,
  ListCatalogItemsPathParams,
  ListCatalogItemsQuery,
} from "@agent-management-platform/types";
import { encodeRequired, httpGET, SERVICE_BASE } from "../../shared/utils";

const CATALOG_ITEMS = `${SERVICE_BASE}/catalog-items`;
/** The most items the server returns in one page. */
const MAX_PAGE = 500;

/** One page of the organization's catalog. */
export async function listCatalogItems(
  _params: ListCatalogItemsPathParams,
  query?: ListCatalogItemsQuery,
  getToken?: () => Promise<string>,
): Promise<CatalogItemListResponse> {
  const token = getToken ? await getToken() : undefined;
  // Pairs, not a record: label repeats.
  const searchParams: string[][] = [];
  if (query?.project) searchParams.push(["project", query.project]);
  query?.label?.forEach((l) => searchParams.push(["label", l]));
  if (query?.limit !== undefined) searchParams.push(["limit", String(query.limit)]);
  if (query?.offset !== undefined) searchParams.push(["offset", String(query.offset)]);

  const res = await httpGET(CATALOG_ITEMS, {
    token,
    searchParams: searchParams.length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Every item of the organization's catalog, read page by page. The console filters them. */
export async function listAllCatalogItems(
  params: ListCatalogItemsPathParams,
  getToken?: () => Promise<string>,
): Promise<CatalogItemListResponse> {
  const list: CatalogItemListResponse["list"] = [];
  for (;;) {
    const page = await listCatalogItems(params, { limit: MAX_PAGE, offset: list.length }, getToken);
    list.push(...page.list);
    const total = page.pagination?.total ?? list.length;
    if (page.list.length === 0 || list.length >= total) {
      const pagination = { limit: list.length, offset: 0, total: list.length };
      return { count: list.length, list, pagination };
    }
  }
}

/** An agent's catalog entry. */
export async function getCatalogAgent(
  params: GetCatalogAgentPathParams,
  getToken?: () => Promise<string>,
): Promise<CatalogAgent> {
  const agent = encodeRequired(params.agentName, "agentName");
  if (!params.projName) throw new Error("Missing required parameter: projName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${CATALOG_ITEMS}/agents/${agent}`, {
    token,
    searchParams: { project: params.projName },
  });
  if (!res.ok) throw await res.json();
  return res.json();
}
