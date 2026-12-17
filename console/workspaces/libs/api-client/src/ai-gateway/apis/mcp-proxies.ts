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
  CreateMCPProxyPathParams,
  DeleteMCPProxyPathParams,
  GetMCPProxyPathParams,
  GetProjectMCPProxyPathParams,
  ListAvailableMCPPoliciesPathParams,
  ListAvailableMCPPoliciesQuery,
  PolicyCatalogResponse,
  ListMCPProxiesPathParams,
  ListMCPProxiesQuery,
  MCPProxy,
  MCPProxyDocument,
  MCPProxyDocumentList,
  MCPProxyEndpoint,
  MCPProxyEndpointSpec,
  MCPGatewayPlacement,
  MCPProxyListResponse,
  MCPProxySpec,
  MCPProxyUpdateSpec,
  MCPServer,
  ProjectMCPProxy,
  UpdateMCPProxyPathParams,
} from "@agent-management-platform/types";
import { encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, SERVICE_BASE } from "../../shared/utils";

const PROXIES = `${SERVICE_BASE}/mcp-proxies`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1";
const KIND = "McpProxy";

export async function listMCPProxies(
  _params: ListMCPProxiesPathParams,
  query?: ListMCPProxiesQuery,
  getToken?: () => Promise<string>,
): Promise<MCPProxyDocumentList> {
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {};
  if (query?.limit !== undefined) {
    searchParams.limit = String(query.limit);
  }
  if (query?.offset !== undefined) {
    searchParams.offset = String(query.offset);
  }
  if (query?.project) {
    searchParams.project = query.project;
  }

  const res = await httpGET(PROXIES, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function listAvailableMCPPolicies(
  _params: ListAvailableMCPPoliciesPathParams,
  query?: ListAvailableMCPPoliciesQuery,
  getToken?: () => Promise<string>,
): Promise<PolicyCatalogResponse> {
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {};
  if (query?.proxyId) {
    searchParams.proxyId = query.proxyId;
  }
  if (query?.endpointId) {
    searchParams.endpointId = query.endpointId;
  }
  if (query?.environmentUuid) {
    searchParams.environmentUuid = query.environmentUuid;
  }

  const res = await httpGET(`${PROXIES}/policies`, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createMCPProxy(
  _params: CreateMCPProxyPathParams,
  body: MCPProxyDocument,
  getToken?: () => Promise<string>,
): Promise<MCPProxyDocument> {
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(PROXIES, body, {
    token,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getMCPProxy(
  params: GetMCPProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPProxyDocument> {
  const proxyId = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${PROXIES}/${proxyId}`, {
    token,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** A project-owned proxy with its per-environment bindings, from the project route. */
export async function getProjectMCPProxy(
  params: GetProjectMCPProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<ProjectMCPProxy> {
  const org = encodeRequired(params.orgName, "orgName");
  const proj = encodeRequired(params.projName, "projName");
  const proxyId = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(
    `${SERVICE_BASE}/orgs/${org}/projects/${proj}/mcp-proxies/${proxyId}`,
    { token },
  );
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function updateMCPProxy(
  params: UpdateMCPProxyPathParams,
  body: MCPProxyDocument<MCPProxyUpdateSpec>,
  getToken?: () => Promise<string>,
): Promise<MCPProxyDocument> {
  const proxyId = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(`${PROXIES}/${proxyId}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteMCPProxy(
  params: DeleteMCPProxyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const proxyId = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpDELETE(`${PROXIES}/${proxyId}`, { token });
  if (!res.ok) throw await res.json();
}

// The UI works on a flat proxy; these convert it to and from the document the API serves.

/** The UI's endpoint: the document's endpoint with where it is placed, from status.gateways. */
function endpointFromDocument(
  endpoint: MCPProxyEndpointSpec,
  placed: MCPGatewayPlacement[],
): MCPProxyEndpoint {
  return { ...endpoint, placements: placed.filter((p) => p.endpoint === endpoint.id) };
}

export function proxyFromDocument(doc: MCPProxyDocument): MCPProxy {
  const { metadata, spec } = doc;
  const placed = doc.status?.gateways ?? [];
  return {
    id: metadata.name,
    name: spec.displayName,
    version: spec.version,
    description: spec.description,
    context: spec.context,
    vhost: spec.vhost,
    mcpServer: spec.mcpServer,
    inCatalog: spec.inCatalog,
    endpoints: spec.endpoints?.map((endpoint) => endpointFromDocument(endpoint, placed)),
    subscriptionPlans: spec.subscriptionPlans,
    projectName: spec.projectName,
    createdBy: doc.status?.createdBy,
    managed: doc.status?.managed,
    createdAt: metadata.creationTimestamp,
    updatedAt: doc.status?.updateTimestamp,
  };
}

/** List rows are sparse documents: the UI's list item is what survives. */
export function proxyListFromDocuments(list: MCPProxyDocumentList): MCPProxyListResponse {
  const items = list.list.map((doc) => {
    const proxy = proxyFromDocument(doc);
    return {
      id: proxy.id,
      name: proxy.name,
      version: proxy.version,
      description: proxy.description,
      context: proxy.context,
      mcpServer: proxy.mcpServer,
      projectName: proxy.projectName,
      createdBy: proxy.createdBy,
      managed: proxy.managed,
      gateways: doc.status?.gateways?.map((g) => g.gatewayId),
      createdAt: proxy.createdAt,
      updatedAt: proxy.updatedAt,
    };
  });
  return {
    count: list.count ?? items.length,
    list: items,
    pagination: {
      count: list.pagination?.total ?? items.length,
      limit: list.pagination?.limit ?? items.length,
      offset: list.pagination?.offset ?? 0,
    },
  };
}

/** The endpoint as the document carries it: its read-only environments and placements dropped. */
// The server's upstream, capabilities and versions ride on an endpoint read only: the proxy
// takes them from its MCP server.
function endpointSpec(endpoint: MCPProxyEndpoint): MCPProxyEndpointSpec {
  const spec: MCPProxyEndpoint = { ...endpoint };
  delete spec.environments;
  delete spec.placements;
  delete spec.upstream;
  delete spec.capabilities;
  delete spec.mcpSpecVersions;
  return spec;
}

export function documentFromProxy(body: MCPProxy): MCPProxyDocument {
  // Spelled out rather than spread: the record fields move to metadata, and a key that never
  // reaches the spec must be a decision here, not a leftover. The round-trip test holds it.
  const spec: MCPProxySpec = {
    displayName: body.name,
    version: body.version,
    description: body.description,
    context: body.context,
    vhost: body.vhost,
    mcpServer: body.mcpServer,
    inCatalog: body.inCatalog,
    projectName: body.projectName,
  };
  // An absent endpoints key leaves the stored endpoints alone; an empty one clears them. The
  // offered plans work the same way: absent keeps them, [] offers none.
  // The environments and placements on an endpoint are read only: the document names gateways
  // (by handle).
  if (body.endpoints !== undefined) {
    spec.endpoints = body.endpoints.map(endpointSpec);
  }
  if (body.subscriptionPlans !== undefined) spec.subscriptionPlans = body.subscriptionPlans;
  return { apiVersion: API_VERSION, kind: KIND, metadata: { name: body.id }, spec };
}

/**
 * The update document. The handle comes from the path's proxy rather than the body, so an edit
 * that drops `id` still names the proxy it changes.
 */
export function updateDocumentFromProxy(
  handle: string,
  body: MCPProxy,
): MCPProxyDocument<MCPProxyUpdateSpec> {
  return { ...documentFromProxy(body), metadata: { name: handle } };
}

/**
 * Copies the MCP server's upstream, capabilities and MCP versions onto each endpoint of the
 * proxy that fronts it, so the proxy's pages show what the gateway serves. Read only: the
 * proxy's documents never send them back.
 */
export function hydrateProxyFromServer(proxy: MCPProxy, server: MCPServer | undefined): MCPProxy {
  if (!server || !proxy.endpoints) return proxy;
  return {
    ...proxy,
    endpoints: proxy.endpoints.map((endpoint) => ({
      ...endpoint,
      upstream: { main: { url: server.upstream.url, auth: server.upstream.auth } },
      capabilities: {
        tools: server.tools ?? [],
        resources: server.resources ?? [],
        prompts: server.prompts ?? [],
      },
      mcpSpecVersions: server.mcpSpecVersions,
    })),
  };
}
