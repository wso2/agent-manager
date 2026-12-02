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
  GetPricingPathParams,
  GetPricingQuery,
  PricingResponse,
} from "@agent-management-platform/types";
import { encodeRequired, httpGET, GATEWAY_BASE } from "../../shared/utils";

/** The model price catalog, filtered and paged (GET /orgs/{org}/pricing). */
export async function getPricing(
  params: GetPricingPathParams,
  query?: GetPricingQuery,
  getToken?: () => Promise<string>,
): Promise<PricingResponse> {
  const org = encodeRequired(params.orgName, "orgName");
  const token = getToken ? await getToken() : undefined;
  const searchParams: Record<string, string> = {};
  if (query?.search) searchParams.search = query.search;
  if (query?.provider) searchParams.provider = query.provider;
  if (query?.sort) searchParams.sort = query.sort;
  if (query?.limit !== undefined) searchParams.limit = String(query.limit);
  if (query?.offset !== undefined) searchParams.offset = String(query.offset);
  const res = await httpGET(`${GATEWAY_BASE}/orgs/${org}/pricing`, { searchParams, token });
  if (!res.ok) throw await res.json();
  return res.json();
}
