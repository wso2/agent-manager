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

import {
  projectAnnotations,
  type A2AProxy,
  type A2AProxyListResponse,
  type A2AProxyPathParams,
  type ListA2AProxiesPathParams,
  type ListA2AProxiesQuery,
  type SetA2AProxyRequest,
} from "@agent-management-platform/types";
import {
  agentRequestOptions,
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../../shared/utils";

const PROXIES = `${SERVICE_BASE}/a2a-proxies`;

// A proxy is named after its agent.
function a2aProxyPath(params: A2AProxyPathParams, suffix = ""): string {
  return `${PROXIES}/${encodeRequired(params.agentName, "agentName")}${suffix}`;
}

/** The agent's A2aProxy document carrying a routing save. */
export function a2aProxyDocument(params: A2AProxyPathParams, body: SetA2AProxyRequest): A2AProxy {
  const agent = params.agentName ?? "";
  return {
    apiVersion: "ai-control-plane.choreolabs.com/v1",
    kind: "A2aProxy",
    metadata: { name: agent, annotations: projectAnnotations(params.projName ?? "") },
    spec: { agent, ...(body.upstreamAuth ? { upstream: { auth: body.upstreamAuth } } : {}) },
  };
}

/** One page of a project's A2A proxies, by name. */
export async function listA2AProxies(
  params: ListA2AProxiesPathParams,
  query: ListA2AProxiesQuery = {},
  getToken?: () => Promise<string>,
): Promise<A2AProxyListResponse> {
  if (!params.projName) throw new Error("projName is required");
  const token = getToken ? await getToken() : undefined;
  const searchParams: Record<string, string> = { project: params.projName };
  if (query.limit !== undefined) searchParams.limit = String(query.limit);
  if (query.offset !== undefined) searchParams.offset = String(query.offset);
  const res = await httpGET(PROXIES, { token, searchParams });
  return res.json();
}

// A direct environment answers 404, which the http helpers throw with status 404.
export async function getA2AProxy(
  params: A2AProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<A2AProxy> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(a2aProxyPath(params), agentRequestOptions(params, token));
  return res.json();
}

/** Routes a direct agent through the gateway; the project is named in the document. */
export async function createA2AProxy(
  params: A2AProxyPathParams,
  body: SetA2AProxyRequest,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  await httpPOST(PROXIES, a2aProxyDocument(params, body), { token });
}

export async function updateA2AProxy(
  params: A2AProxyPathParams,
  body: SetA2AProxyRequest,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  await httpPUT(
    a2aProxyPath(params), a2aProxyDocument(params, body), agentRequestOptions(params, token),
  );
}

export async function deleteA2AProxy(
  params: A2AProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  await httpDELETE(a2aProxyPath(params), agentRequestOptions(params, token));
}

export async function refreshA2AProxy(
  params: A2AProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  await httpPOST(a2aProxyPath(params, "/refresh"), {}, agentRequestOptions(params, token));
}
