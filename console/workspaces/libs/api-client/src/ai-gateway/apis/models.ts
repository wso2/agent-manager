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
  CreateModelAPIKeyPathParams,
  CreateModelPathParams,
  DeleteModelPathParams,
  GetModelPathParams,
  ListAPIKeysResponse,
  ListModelAPIKeysPathParams,
  ListModelConsumersPathParams,
  ListModelsPathParams,
  ListModelsQuery,
  ModelConsumerListResponse,
  ModelDocument,
  ModelErrorResponse,
  ModelListResponse,
  ModelSpec,
  ModelUpdateOptions,
  RevokeModelAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateModelAPIKeyPathParams,
  UpdateModelPathParams,
} from "@agent-management-platform/types";
import { encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, GATEWAY_BASE } from "../../shared/utils";

const MODELS = `${GATEWAY_BASE}/models`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1";

/** Wraps a spec in the Model document envelope a POST or PUT takes. */
export function modelDocument(name: string, spec: ModelSpec): ModelDocument {
  return { apiVersion: API_VERSION, kind: "Model", metadata: { name }, spec };
}

/** Query params for a PUT: force only when asked, so a plain edit sends none. */
export function forceSearchParams(
  options?: ModelUpdateOptions,
): Record<string, string> | undefined {
  return options?.force ? { force: "true" } : undefined;
}

/**
 * The refusal body ({message, code, additionalData}) of a failed Model or
 * endpoint call. The write helpers throw an Error carrying it as `.body`; a
 * parsed body thrown as-is is accepted too. Undefined when there is none.
 */
export function modelErrorFromError(error: unknown): ModelErrorResponse | undefined {
  if (!error || typeof error !== "object") return undefined;
  const body = (error as { body?: unknown }).body;
  const candidate = body && typeof body === "object" ? body : error;
  const code = (candidate as { code?: unknown }).code;
  if (typeof code !== "string") return undefined;
  return candidate as ModelErrorResponse;
}

function listSearchParams(query?: ListModelsQuery): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  if (query?.limit !== undefined) out.limit = String(query.limit);
  if (query?.offset !== undefined) out.offset = String(query.offset);
  if (query?.provider) out.provider = query.provider;
  if (query?.endpoint) out.endpoint = query.endpoint;
  if (query?.gateway) out.gateway = query.gateway;
  if (query?.deployed !== undefined) out.deployed = String(query.deployed);
  return Object.keys(out).length ? out : undefined;
}

export async function listModels(
  _params: ListModelsPathParams,
  query?: ListModelsQuery,
  getToken?: () => Promise<string>,
): Promise<ModelListResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(MODELS, { token, searchParams: listSearchParams(query) });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getModel(
  params: GetModelPathParams,
  getToken?: () => Promise<string>,
): Promise<ModelDocument> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${MODELS}/${id}`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createModel(
  _params: CreateModelPathParams,
  body: ModelDocument,
  getToken?: () => Promise<string>,
): Promise<ModelDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(MODELS, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the whole spec; omit spec.gateways to keep the placement. */
export async function updateModel(
  params: UpdateModelPathParams,
  body: ModelDocument,
  options?: ModelUpdateOptions,
  getToken?: () => Promise<string>,
): Promise<ModelDocument> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${MODELS}/${id}`, body, {
    token,
    searchParams: forceSearchParams(options),
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteModel(
  params: DeleteModelPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${MODELS}/${id}`, { token });
  if (!res.ok) throw await res.json();
}

export async function listModelConsumers(
  params: ListModelConsumersPathParams,
  getToken?: () => Promise<string>,
): Promise<ModelConsumerListResponse> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${MODELS}/${id}/consumers`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

// -----------------------------------------------------------------------------
// Model API keys
// -----------------------------------------------------------------------------

export async function listModelAPIKeys(
  params: ListModelAPIKeysPathParams,
  getToken?: () => Promise<string>,
): Promise<ListAPIKeysResponse> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${MODELS}/${id}/api-keys`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createModelAPIKey(
  params: CreateModelAPIKeyPathParams,
  body: CreateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<CreateLLMAPIKeyResponse> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${MODELS}/${id}/api-keys`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function rotateModelAPIKey(
  params: RotateModelAPIKeyPathParams,
  body: RotateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<RotateLLMAPIKeyResponse> {
  const id = encodeRequired(params.modelId, "modelId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${MODELS}/${id}/api-keys/${keyName}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function revokeModelAPIKey(
  params: RevokeModelAPIKeyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.modelId, "modelId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${MODELS}/${id}/api-keys/${keyName}`, { token });
  if (!res.ok) throw await res.json();
}
