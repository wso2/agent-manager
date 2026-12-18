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
  CreateModelPathParams,
  DeleteModelPathParams,
  GetModelPathParams,
  ListModelsPathParams,
  ListModelsQuery,
  ModelDocument,
  ModelListResponse,
  ModelSpec,
  ModelUpdateOptions,
  UpdateModelPathParams,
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

// Models: the core's documents. Their gateway settings and placement are the AI Gateway's
// (ai-gateway/apis/model-gateway).
const MODELS = `${SERVICE_BASE}/models`;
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

function listSearchParams(query?: ListModelsQuery): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  if (query?.limit !== undefined) out.limit = String(query.limit);
  if (query?.offset !== undefined) out.offset = String(query.offset);
  if (query?.provider) out.provider = query.provider;
  if (query?.endpoint) out.endpoint = query.endpoint;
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

/**
 * Lists every Model the filters match, reading the list page by page: the API returns at most
 * 100 per request.
 */
export async function listAllModels(
  params: ListModelsPathParams,
  filters?: Omit<ListModelsQuery, "limit" | "offset">,
  getToken?: () => Promise<string>,
): Promise<ModelListResponse> {
  const list = await readAllPages(async (limit, offset) => {
    const page = await listModels(params, { ...filters, limit, offset }, getToken);
    return { items: page.list ?? [], total: page.pagination?.total };
  });
  return {
    count: list.length,
    list,
    pagination: { limit: list.length, offset: 0, total: list.length },
  };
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

/** Replaces the whole spec. */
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

/** Ends a module's management of the Model: it stays, as one users may change or delete. */
export async function detachModel(
  params: DeleteModelPathParams,
  getToken?: () => Promise<string>,
): Promise<ModelDocument> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${MODELS}/${id}/detach`, {}, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
