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
  CreateCustomEvaluatorRequest,
  CustomEvaluatorPathParams,
  EvaluatorListQuery,
  EvaluatorListResponse,
  EvaluatorResponse,
  GetEvaluatorPathParams,
  ListEvaluatorsPathParams,
  UpdateCustomEvaluatorRequest,
} from "@agent-management-platform/types";
import { encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, SERVICE_BASE } from "../../shared/utils";

/** The observability module's evaluators; the organization comes from the token. */
const EVALUATORS = `${SERVICE_BASE}/observability/evaluators`;

export async function listEvaluators(
  _params: ListEvaluatorsPathParams,
  query?: EvaluatorListQuery,
  getToken?: () => Promise<string>
): Promise<EvaluatorListResponse> {
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {};
  if (query) {
    if (query.limit !== undefined) {
      searchParams.limit = String(query.limit);
    }
    if (query.offset !== undefined) {
      searchParams.offset = String(query.offset);
    }
    if (query.tags && query.tags.length > 0) {
      searchParams.tags = query.tags.join(",");
    }
    if (query.search) {
      searchParams.search = query.search;
    }
    if (query.provider) {
      searchParams.provider = query.provider;
    }
    if (query.source) {
      searchParams.source = query.source;
    }
  }

  const res = await httpGET(EVALUATORS, {
    searchParams: Object.keys(searchParams).length > 0 ? searchParams : undefined,
    token,
  });
  return res.json();
}

export async function getEvaluator(
  params: GetEvaluatorPathParams,
  getToken?: () => Promise<string>
): Promise<EvaluatorResponse> {
  const identifier = encodeRequired(params.evaluatorId, "evaluatorId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${EVALUATORS}/${identifier}`, { token });
  return res.json();
}

export async function createCustomEvaluator(
  _params: ListEvaluatorsPathParams,
  body: CreateCustomEvaluatorRequest,
  getToken?: () => Promise<string>
): Promise<EvaluatorResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(EVALUATORS, body, { token });
  return res.json();
}

export async function updateCustomEvaluator(
  params: CustomEvaluatorPathParams,
  body: UpdateCustomEvaluatorRequest,
  getToken?: () => Promise<string>
): Promise<EvaluatorResponse> {
  const identifier = encodeRequired(params.identifier, "identifier");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${EVALUATORS}/${identifier}`, body, { token });
  return res.json();
}

export async function deleteCustomEvaluator(
  params: CustomEvaluatorPathParams,
  getToken?: () => Promise<string>
): Promise<void> {
  const identifier = encodeRequired(params.identifier, "identifier");
  const token = getToken ? await getToken() : undefined;
  await httpDELETE(`${EVALUATORS}/${identifier}`, { token });
}
