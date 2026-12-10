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
  CreateLLMAPIKeyRequest,
  CreateLLMAPIKeyResponse,
  CreateModelEndpointAPIKeyPathParams,
  CreateModelEndpointPathParams,
  DeleteModelEndpointPathParams,
  GetModelEndpointPathParams,
  ListAPIKeysResponse,
  ListModelEndpointAPIKeysPathParams,
  ListModelEndpointsPathParams,
  ListModelEndpointsQuery,
  ModelEndpointDocument,
  ModelEndpointListResponse,
  ModelEndpointSpec,
  ModelUpdateOptions,
  RevokeModelEndpointAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateModelEndpointAPIKeyPathParams,
  UpdateModelEndpointPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, GATEWAY_BASE,
} from "../../shared/utils";
import { forceSearchParams } from "./models";

const ENDPOINTS = `${GATEWAY_BASE}/model-endpoints`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1";

/** Wraps a spec in the ModelEndpoint document envelope a POST or PUT takes. */
export function modelEndpointDocument(
  name: string,
  spec: ModelEndpointSpec,
): ModelEndpointDocument {
  return { apiVersion: API_VERSION, kind: "ModelEndpoint", metadata: { name }, spec };
}

/** The reserved `openai` endpoint comes first in the list and is read-only. */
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

/** Replaces the whole spec; omit spec.gateways to keep the placement. */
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

// -----------------------------------------------------------------------------
// Model endpoint API keys: clients authenticate at the endpoint they call.
// -----------------------------------------------------------------------------

export async function listModelEndpointAPIKeys(
  params: ListModelEndpointAPIKeysPathParams,
  getToken?: () => Promise<string>,
): Promise<ListAPIKeysResponse> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${ENDPOINTS}/${id}/api-keys`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createModelEndpointAPIKey(
  params: CreateModelEndpointAPIKeyPathParams,
  body: CreateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<CreateLLMAPIKeyResponse> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${ENDPOINTS}/${id}/api-keys`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function rotateModelEndpointAPIKey(
  params: RotateModelEndpointAPIKeyPathParams,
  body: RotateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<RotateLLMAPIKeyResponse> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${ENDPOINTS}/${id}/api-keys/${keyName}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function revokeModelEndpointAPIKey(
  params: RevokeModelEndpointAPIKeyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${ENDPOINTS}/${id}/api-keys/${keyName}`, { token });
  if (!res.ok) throw await res.json();
}
