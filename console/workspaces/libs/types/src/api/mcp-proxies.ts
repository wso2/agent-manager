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

import type { DocumentMetadata, ListQuery, ManagedDocumentStatus, ManagedStatus, OrgPathParams, OrgProjPathParams } from "./common";
import type {
  APIKeySecurity,
  GatewayPlacement,
  Resilience,
  SecurityConfig,
  UpstreamConfig,
} from "./llm-providers";

export interface MCPProxyCapabilities {
  tools?: Record<string, unknown>[];
  resources?: Record<string, unknown>[];
  prompts?: Record<string, unknown>[];
}

export interface MCPProxyPolicy {
  name: string;
  version: string;
  displayName?: string;
  executionCondition?: string;
  params?: Record<string, unknown>;
}

/**
 * MCPEndpointConfig is the configuration of a single MCP proxy endpoint: the gateway settings
 * (resilience, policies, security) the proxy's MCP server is served with. The upstream, the
 * capabilities and the MCP versions are the MCP server's: the console copies them onto each
 * endpoint of a proxy it reads, read only, and never sends them. Scopes gating individual
 * tools are managed separately, at the proxy level (see MCPProxyScopeResponse).
 */
export interface MCPEndpointConfig {
  resilience?: Resilience;
  policies?: MCPProxyPolicy[];
  security?: SecurityConfig;
  /** The MCP server's upstream (read only, credential redacted). */
  upstream?: UpstreamConfig;
  /** The MCP server's tools, resources and prompts (read only). */
  capabilities?: MCPProxyCapabilities;
  /** The MCP versions the MCP server supports (read only). */
  mcpSpecVersions?: string[];
}

/**
 * MCPEndpointEnvironment is one endpoint→environment binding. Only a project-owned proxy has
 * them (its project route reports per-environment bindings; see projectMCPProxyEndpoints). An
 * org proxy's endpoint names gateways instead, and its placement is in `placements`. Never sent.
 */
export interface MCPEndpointEnvironment {
  environmentUuid: string;
  deploymentStatus?: "Deployed" | "Undeployed";
  gatewayId?: string;
}

/** One gateway an MCP proxy is placed on, as the document's status reports it. */
export interface MCPGatewayPlacement extends GatewayPlacement {
  /** Sent by older servers only: the id of the endpoint placed on this gateway. */
  endpoint?: string;
}

/**
 * MCPProxyEndpoint is one deployable endpoint of an MCP proxy. Its id is unique within the
 * parent proxy. The endpoint's flat config (upstream/policies/capabilities/security) applies
 * to every gateway it is placed on.
 */
export interface MCPProxyEndpoint extends MCPEndpointConfig {
  id: string;
  name?: string;
  /**
   * Handles (metadata.name) of the egress gateways the endpoint is deployed to; the API
   * refuses a UUID. A PUT replaces the list: a
   * gateway left out is undeployed. At most one gateway per environment, and a gateway carries
   * one endpoint of a proxy.
   */
  gateways?: string[];
  /**
   * Where the endpoint is placed and its state on each gateway (DEPLOYING, DEPLOYED, FAILED,
   * ...), from the document's status. Read only; never sent.
   */
  placements?: MCPGatewayPlacement[];
  /** A project proxy's per-environment bindings (see MCPEndpointEnvironment). Never sent. */
  environments?: MCPEndpointEnvironment[];
}

/** An endpoint as the API document carries it. */
export type MCPProxyEndpointSpec = Omit<
  MCPProxyEndpoint,
  "placements" | "environments" | "upstream" | "capabilities" | "mcpSpecVersions"
>;

/**
 * MCPProxy is an org-level grouping. Name/version/context/vhost are shared
 * metadata; the deployable config lives on each endpoint in endpoints. The proxy itself
 * deploys nothing to any gateway.
 */
export interface MCPProxy {
  id: string;
  inCatalog?: boolean;
  name: string;
  version: string;
  description?: string;
  createdBy?: string;
  /** Set while a gateway manages the proxy: only the editable fields may change. */
  managed?: ManagedStatus;
  context?: string;
  vhost?: string;
  /**
   * Handle of the core MCP server the proxy fronts, which gives it its upstream, credential,
   * capabilities and MCP versions. Required on writes; absent for a project-owned proxy.
   */
  mcpServer?: string;
  /**
   * Set by the console when the proxy's MCP server could not be read (no access, or a
   * failure): the endpoints then lack the server's upstream and tools. Never sent.
   */
  mcpServerUnreadable?: boolean;
  /**
   * Absent on a project-owned proxy (projectName set): its per-environment data is on the
   * project route, see ProjectMCPProxy.
   */
  endpoints?: MCPProxyEndpoint[];
  /**
   * Handles of the subscription plans the proxy offers (needs the AI Hub module). Org proxies
   * only.
   */
  subscriptionPlans?: string[];
  /** The project the proxy lives in, fixed once created. Absent for an org proxy. */
  projectName?: string;
  createdAt?: string;
  updatedAt?: string;
}

/** A project proxy binding's security. Phase 1 has an API key or none (enabled false). */
export interface ProjectMCPProxyEnvironmentSecurity {
  enabled?: boolean;
  apiKey?: APIKeySecurity;
}

/** One environment binding of a project-owned MCP proxy, as the project route reports it. */
export interface ProjectMCPProxyEnvironment {
  environmentName: string;
  environmentUuid: string;
  context: string;
  deploymentStatus?: "Deploying" | "Deployed" | "Failed";
  deploymentStatusReason?: string;
  gatewayId?: string;
  publicUrl?: string;
  security?: ProjectMCPProxyEnvironmentSecurity;
  updatedAt?: string;
}

/** The OpenChoreo component endpoint a project MCP proxy fronts. */
export interface MCPProxySource {
  componentName: string;
  endpointName: string;
}

/** A project-owned MCP proxy (GET /orgs/{org}/projects/{proj}/mcp-proxies/{proxyId}). */
export interface ProjectMCPProxy {
  id: string;
  name: string;
  description?: string;
  version: string;
  context: string;
  mcpSpecVersion?: string;
  projectName: string;
  source: MCPProxySource;
  environments: ProjectMCPProxyEnvironment[];
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface MCPProxyListItem {
  id?: string;
  name?: string;
  version?: string;
  description?: string;
  createdBy?: string;
  managed?: ManagedStatus;
  /** Handles (ids) of the gateways the proxy is placed on. */
  gateways?: string[];
  context?: string;
  status?: "pending" | "deployed" | "failed";
  /** Handle of the MCP server the proxy fronts. */
  mcpServer?: string;
  /** Set for a project-scoped proxy: the project that owns it. Absent for an org proxy. */
  projectName?: string;
  createdAt?: string;
  updatedAt?: string;
}

/** A URL proxy's upstream credential, as the document carries it; the value is never read back. */
export interface MCPProxyUpstreamAuth {
  type: string;
  header?: string;
  value?: string;
}

/** A URL proxy's upstream: the URL it fronts, instead of an MCP server. */
export interface MCPProxyUpstream {
  url: string;
  auth?: MCPProxyUpstreamAuth;
}

/**
 * The proxy's desired state, as the API document carries it. A proxy has one endpoint, so its
 * gateway settings sit on the spec; the console reads them as the UI's one endpoint (see
 * proxyFromDocument). metadata.name carries the handle and spec.displayName the label, and the
 * project is the metadata annotation AMP_PROJECT_ANNOTATION.
 */
export type MCPProxySpec = Omit<
  MCPProxy,
  | "id"
  | "name"
  | "createdBy"
  | "managed"
  | "createdAt"
  | "updatedAt"
  | "endpoints"
  | "mcpServerUnreadable"
  | "projectName"
> & {
  displayName: string;
  /** The source when there is no mcpServer: exactly one of the two is set. */
  upstream?: MCPProxyUpstream;
  resilience?: Resilience;
  policies?: MCPProxyPolicy[];
  security?: SecurityConfig;
  /**
   * Handles of the egress gateways the proxy is placed on. Absent on a PUT keeps the placement;
   * [] undeploys it.
   */
  gateways?: string[];
  /** What the proxy serves, read only: the URL's, fetched by the server. */
  mcpSpecVersions?: string[];
  tools?: Record<string, unknown>[];
  prompts?: Record<string, unknown>[];
  resources?: Record<string, unknown>[];
};

/** A PUT keeps any spec field it leaves out, so only displayName is required. */
export type MCPProxyUpdateSpec = Partial<MCPProxySpec> & { displayName: string };

export interface MCPProxyDocument<S = MCPProxySpec> {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "McpProxy";
  metadata: DocumentMetadata;
  spec: S;
  /** The audit fields, and the gateways each endpoint is placed on. */
  status?: ManagedDocumentStatus & { gateways?: MCPGatewayPlacement[] };
}

export interface MCPProxyDocumentList {
  count?: number;
  list: MCPProxyDocument[];
  pagination?: { limit?: number; offset?: number; total?: number };
}

export interface MCPProxyPagination {
  count: number;
  limit: number;
  offset: number;
}

export interface MCPProxyListResponse {
  count: number;
  list: MCPProxyListItem[];
  pagination: MCPProxyPagination;
}

export type CreateMCPProxyPathParams = OrgPathParams;
export type DeleteMCPProxyPathParams = OrgPathParams & { proxyId: string };
export type GetMCPProxyPathParams = OrgPathParams & { proxyId: string };
export type GetProjectMCPProxyPathParams = OrgProjPathParams & { proxyId: string };
export type UpdateMCPProxyPathParams = OrgPathParams & { proxyId: string };
export type ListMCPProxiesPathParams = OrgPathParams;
export type ListProjectMCPProxiesPathParams = OrgProjPathParams;
export type ListAvailableMCPPoliciesPathParams = OrgPathParams;
export interface ListAvailableMCPPoliciesQuery {
  /** MCP proxy handle; scopes availability to the gateways the proxy is deployed on. */
  proxyId?: string;
  /**
   * Endpoint handle (the endpoint's `id`); used with proxyId to scope
   * availability to the gateways that endpoint is deployed on, since policies
   * are saved per endpoint.
   */
  endpointId?: string;
  /**
   * Environment UUID; used with proxyId to scope availability to the gateways
   * the proxy is deployed on in that environment.
   */
  environmentUuid?: string;
}
export type ListMCPProxiesQuery = ListQuery & {
  /**
   * OpenChoreo project name. When set, the list also includes that project's
   * project-scoped MCP proxies alongside the org-level ones.
   */
  project?: string;
  /** Also list every project's proxies. The API refuses it along with `project`. */
  allProjects?: boolean;
};
