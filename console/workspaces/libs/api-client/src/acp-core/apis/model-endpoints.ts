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
  CreateModelEndpointPathParams,
  DeleteModelEndpointPathParams,
  GetModelEndpointPathParams,
  ListModelEndpointsPathParams,
  ListModelEndpointsQuery,
  ModelEndpointDocument,
  ModelEndpointListResponse,
  ModelEndpointSpec,
  ModelUpdateOptions,
  UpdateModelEndpointPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../../shared/utils";
import { readAllPages } from "../../shared/pagination";
import { forceSearchParams } from "./models";

// Model endpoints: the core's documents. Their security, transformers, policies, placement and
// API keys are the AI Gateway's (ai-gateway/apis/model-gateway).
const ENDPOINTS = `${SERVICE_BASE}/model-endpoints`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1";

export function modelEndpointDocument(
  name: string,
  spec: ModelEndpointSpec,
): ModelEndpointDocument {
  return { apiVersion: API_VERSION, kind: "ModelEndpoint", metadata: { name }, spec };
}

/**
 * Lists every model endpoint, reading the list page by page: the API returns at most 100 per
 * request.
 */
export async function listAllModelEndpoints(
  params: ListModelEndpointsPathParams,
  getToken?: () => Promise<string>,
): Promise<ModelEndpointListResponse> {
  const list = await readAllPages(async (limit, offset) => {
    const page = await listModelEndpoints(params, { limit, offset }, getToken);
    return { items: page.list ?? [], total: page.pagination?.total };
  });
  return {
    count: list.length,
    list,
    pagination: { limit: list.length, offset: 0, total: list.length },
  };
}

export async function listModelEndpoints(
  _params: ListModelEndpointsPathParams,
  query?: ListModelEndpointsQuery,
  getToken?: () => Promise<string>,
): Promise<ModelEndpointListResponse> {
  const token = getToken ? await getToken() : undefined;
  const searchParams: Record<string, string> = {};
  if (query?.limit !== undefined) searchParams.limit = String(query.limit);
  if (query?.offset !== undefined) searchParams.offset = String(query.offset);
  const res = await httpGET(ENDPOINTS, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getModelEndpoint(
  params: GetModelEndpointPathParams,
  getToken?: () => Promise<string>,
): Promise<ModelEndpointDocument> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${ENDPOINTS}/${id}`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createModelEndpoint(
  _params: CreateModelEndpointPathParams,
  body: ModelEndpointDocument,
  getToken?: () => Promise<string>,
): Promise<ModelEndpointDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(ENDPOINTS, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the whole spec. */
export async function updateModelEndpoint(
  params: UpdateModelEndpointPathParams,
  body: ModelEndpointDocument,
  options?: ModelUpdateOptions,
  getToken?: () => Promise<string>,
): Promise<ModelEndpointDocument> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${ENDPOINTS}/${id}`, body, {
    token,
    searchParams: forceSearchParams(options),
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteModelEndpoint(
  params: DeleteModelEndpointPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${ENDPOINTS}/${id}`, { token });
  if (!res.ok) throw await res.json();
}
