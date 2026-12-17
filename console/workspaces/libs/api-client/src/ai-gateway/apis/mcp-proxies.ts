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
  projectOf,
  type CreateMCPProxyPathParams,
  type DeleteMCPProxyPathParams,
  type GetMCPProxyPathParams,
  type GetProjectMCPProxyPathParams,
  type ListAvailableMCPPoliciesPathParams,
  type ListAvailableMCPPoliciesQuery,
  type ListMCPProxiesPathParams,
  type ListMCPProxiesQuery,
  type MCPProxy,
  type MCPProxyDocument,
  type MCPProxyDocumentList,
  type MCPProxyEndpoint,
  type MCPProxyListResponse,
  type MCPProxySpec,
  type MCPProxyUpdateSpec,
  type MCPServer,
  type PolicyCatalogResponse,
  type ProjectMCPProxy,
  type UpdateMCPProxyPathParams,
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
  if (query?.allProjects) {
    searchParams.allProjects = "true";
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

// The UI works on a flat proxy with a list of endpoints; these convert it to and from the
// document the API serves. A proxy now has exactly one endpoint, whose gateway settings sit on
// the document's spec: the UI sees them as its one endpoint, so its pages work unchanged.

/** The id the UI gives the proxy's one endpoint; the API never sees it. */
export const MCP_PROXY_ENDPOINT_ID = "default";

/**
 * The proxy's one endpoint, built from the spec, placed on every gateway status reports. A URL
 * proxy's endpoint also carries what the URL serves (a server's proxy gets it from its server,
 * see hydrateProxyFromServer). A proxy with neither source (one an agent published before
 * the redesign) has no endpoint, as before.
 */
function endpointFromDocument(doc: MCPProxyDocument): MCPProxyEndpoint | undefined {
  const { spec } = doc;
  if (!spec.mcpServer && !spec.upstream) return undefined;
  const endpoint: MCPProxyEndpoint = {
    id: MCP_PROXY_ENDPOINT_ID,
    gateways: spec.gateways ?? [],
    placements: doc.status?.gateways ?? [],
  };
  if (spec.resilience !== undefined) endpoint.resilience = spec.resilience;
  if (spec.policies !== undefined) endpoint.policies = spec.policies;
  if (spec.security !== undefined) endpoint.security = spec.security;
  if (spec.upstream) {
    endpoint.upstream = { main: { url: spec.upstream.url, auth: spec.upstream.auth } } as MCPProxyEndpoint["upstream"];
    endpoint.capabilities = {
      tools: spec.tools ?? [],
      resources: spec.resources ?? [],
      prompts: spec.prompts ?? [],
    };
    endpoint.mcpSpecVersions = spec.mcpSpecVersions;
  }
  return endpoint;
}

export function proxyFromDocument(doc: MCPProxyDocument): MCPProxy {
  const { metadata, spec } = doc;
  const endpoint = endpointFromDocument(doc);
  const project = projectOf(metadata);
  return {
    id: metadata.name,
    name: spec.displayName,
    version: spec.version,
    description: spec.description,
    context: spec.context,
    vhost: spec.vhost,
    mcpServer: spec.mcpServer,
    inCatalog: spec.inCatalog,
    endpoints: endpoint ? [endpoint] : undefined,
    subscriptionPlans: spec.subscriptionPlans,
    projectName: project || undefined,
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
  };
  // The first endpoint is the proxy's one endpoint: its gateways, resilience, policies and
  // security become the spec's. The server's upstream, capabilities and versions ride on it read
  // only, and its environments and placements are derived: none of them is sent.
  // An absent endpoints key leaves the stored placement and settings alone; an empty one
  // undeploys the proxy. The offered plans work the same way: absent keeps them, [] offers none.
  if (body.endpoints !== undefined) {
    const [endpoint] = body.endpoints;
    spec.gateways = endpoint?.gateways ?? [];
    if (endpoint?.resilience !== undefined) spec.resilience = endpoint.resilience;
    if (endpoint?.policies !== undefined) spec.policies = endpoint.policies;
    if (endpoint?.security !== undefined) spec.security = endpoint.security;
    // A URL proxy's source is its endpoint's upstream: the API needs it on every write, as
    // mcpServer is for a server's proxy. The stored credential is never read back, so an auth
    // without a value keeps it, and one with a value replaces it.
    const upstream = body.mcpServer ? undefined : upstreamOf(endpoint);
    if (upstream) spec.upstream = upstream;
  }
  if (body.subscriptionPlans !== undefined) spec.subscriptionPlans = body.subscriptionPlans;
  // A server's proxy is named after its server: the API refuses any other name.
  const name = body.mcpServer || body.id;
  const metadata: MCPProxyDocument["metadata"] = { name };
  if (body.projectName) metadata.annotations = projectAnnotations(body.projectName);
  return { apiVersion: API_VERSION, kind: KIND, metadata, spec };
}

/** A URL proxy's upstream as the document carries it, from the UI's one endpoint. */
function upstreamOf(endpoint: MCPProxyEndpoint | undefined): MCPProxySpec["upstream"] {
  const main = endpoint?.upstream?.main;
  if (!main?.url) return undefined;
  const upstream: NonNullable<MCPProxySpec["upstream"]> = { url: main.url };
  if (main.auth) {
    const { type, header, value } = main.auth;
    upstream.auth = { type };
    if (header) upstream.auth.header = header;
    if (value) upstream.auth.value = value;
  }
  return upstream;
}

/**
 * The update document. The handle comes from the path's proxy rather than the body, so an edit
 * that drops `id` still names the proxy it changes.
 */
export function updateDocumentFromProxy(
  handle: string,
  body: MCPProxy,
): MCPProxyDocument<MCPProxyUpdateSpec> {
  const document = documentFromProxy(body);
  return { ...document, metadata: { ...document.metadata, name: handle } };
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
