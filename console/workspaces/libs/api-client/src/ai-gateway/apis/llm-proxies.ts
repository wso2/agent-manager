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
  CreateLLMProxyAPIKeyPathParams,
  DeleteLLMProxyPathParams,
  GetLLMProxyPathParams,
  ListAPIKeysResponse,
  ListLLMProxiesPathParams,
  ListLLMProxyAPIKeysPathParams,
  LLMProxyListResponse,
  LlmProxyDocument,
  RevokeLLMProxyAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateLLMProxyAPIKeyPathParams,
  UpdateLLMProxyPathParams,
} from "@agent-management-platform/types";
import { encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, SERVICE_BASE } from "../../shared/utils";

interface PaginationQuery {
  limit?: number;
  offset?: number;
}

const PROXIES = `${SERVICE_BASE}/llm-proxies`;

// The project goes in the query, which encodes it, so it is not pre-encoded like a path segment.
function requiredProject(project: string | undefined): string {
  if (!project) throw new Error("Missing required parameter: projName");
  return project;
}

export async function listLLMProxies(
  params: ListLLMProxiesPathParams,
  query?: PaginationQuery,
  getToken?: () => Promise<string>,
): Promise<LLMProxyListResponse> {
  const proj = requiredProject(params.projName);
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = { project: proj };
  if (query?.limit !== undefined) {
    searchParams.limit = String(query.limit);
  }
  if (query?.offset !== undefined) {
    searchParams.offset = String(query.offset);
  }

  const res = await httpGET(PROXIES, { token, searchParams });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** The project is named by the document's project annotation. */
export async function createLLMProxy(
  body: LlmProxyDocument,
  getToken?: () => Promise<string>,
): Promise<LlmProxyDocument> {
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(PROXIES, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getLLMProxy(
  params: GetLLMProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<LlmProxyDocument> {
  const proj = requiredProject(params.projName);
  const id = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${PROXIES}/${id}`, { token, searchParams: { project: proj } });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the spec; metadata.name and the project annotation must match the route. */
export async function updateLLMProxy(
  params: UpdateLLMProxyPathParams,
  body: LlmProxyDocument,
  getToken?: () => Promise<string>,
): Promise<LlmProxyDocument> {
  const proj = requiredProject(params.projName);
  const id = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(`${PROXIES}/${id}`, body, { token, searchParams: { project: proj } });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteLLMProxy(
  params: DeleteLLMProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const proj = requiredProject(params.projName);
  const id = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpDELETE(`${PROXIES}/${id}`, { token, searchParams: { project: proj } });
  if (!res.ok) throw await res.json();
}

// -----------------------------------------------------------------------------
// LLM API keys — proxy
// -----------------------------------------------------------------------------

export async function listLLMProxyAPIKeys(
  params: ListLLMProxyAPIKeysPathParams,
  getToken?: () => Promise<string>,
): Promise<ListAPIKeysResponse> {
  const proj = requiredProject(params.projName);
  const id = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(
    `${PROXIES}/${id}/api-keys`,
    { token, searchParams: { project: proj } },
  );
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createLLMProxyAPIKey(
  params: CreateLLMProxyAPIKeyPathParams,
  body: CreateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<CreateLLMAPIKeyResponse> {
  const proj = requiredProject(params.projName);
  const id = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(
    `${PROXIES}/${id}/api-keys`,
    body,
    { token, searchParams: { project: proj } },
  );
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function rotateLLMProxyAPIKey(
  params: RotateLLMProxyAPIKeyPathParams,
  body: RotateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<RotateLLMAPIKeyResponse> {
  const proj = requiredProject(params.projName);
  const id = encodeRequired(params.proxyId, "proxyId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(
    `${PROXIES}/${id}/api-keys/${keyName}`,
    body,
    { token, searchParams: { project: proj } },
  );
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function revokeLLMProxyAPIKey(
  params: RevokeLLMProxyAPIKeyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const proj = requiredProject(params.projName);
  const id = encodeRequired(params.proxyId, "proxyId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;

  const res = await httpDELETE(
    `${PROXIES}/${id}/api-keys/${keyName}`,
    { token, searchParams: { project: proj } },
  );
  if (!res.ok) throw await res.json();
}
