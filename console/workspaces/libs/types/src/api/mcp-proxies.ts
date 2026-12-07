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

import type { DocumentMetadata, DocumentStatus, ListQuery, OrgPathParams, OrgProjPathParams } from "./common";
import type {
  APIKeySecurity,
  GatewayPlacement,
  Resilience,
  SecurityConfig,
  UpstreamAuth,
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

export interface MCPPolicyAvailableItem {
  name: string;
  version: string;
}

export interface MCPPolicyAvailabilityResponse {
  count: number;
  list: MCPPolicyAvailableItem[];
}

/**
 * MCPEndpointConfig is the deployable configuration of a single MCP proxy endpoint:
 * upstream (URL + auth), policies, capabilities and security. It is the flat config
 * carried on each MCPProxyEndpoint. Environment binding and per-environment deployment
 * status live on MCPEndpointEnvironment, not here. Scopes gating individual tools are
 * managed separately, at the proxy level (see MCPProxyScopeResponse).
 */
export interface MCPEndpointConfig {
  upstream?: UpstreamConfig;
  resilience?: Resilience;
  policies?: MCPProxyPolicy[];
  capabilities?: MCPProxyCapabilities;
  /** MCP versions this endpoint's server supports, from its fetch-server-info answer. */
  mcpSpecVersions?: string[];
  security?: SecurityConfig;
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

/** One gateway an MCP proxy endpoint is placed on, as the document's status reports it. */
export interface MCPGatewayPlacement extends GatewayPlacement {
  /** The id of the endpoint placed on this gateway. */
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
export type MCPProxyEndpointSpec = Omit<MCPProxyEndpoint, "placements" | "environments">;

/**
 * MCPProxy is an org-level grouping. Name/version/context/vhost/mcpSpecVersion are shared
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
  context?: string;
  vhost?: string;
  mcpSpecVersion?: string;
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
  /** Set for a project-owned proxy (read only on the org routes). Absent for an org proxy. */
  projectName?: string;
  readOnly?: boolean;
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
  context?: string;
  status?: "pending" | "deployed" | "failed";
  mcpSpecVersion?: string;
  /** Set for a project-scoped proxy: the project that owns it. Absent for an org proxy. */
  projectName?: string;
  readOnly?: boolean;
  /** Gateways the proxy is placed on, from status.gateways. */
  gateways?: string[];
  createdAt?: string;
  updatedAt?: string;
}

/**
 * The proxy's desired state. metadata.name carries the handle and spec.displayName the label,
 * so neither `id` nor `name` appears here; the record fields live on metadata.
 */
export type MCPProxySpec = Omit<
  MCPProxy,
  "id" | "name" | "createdBy" | "readOnly" | "createdAt" | "updatedAt" | "endpoints"
> & {
  displayName: string;
  endpoints?: MCPProxyEndpointSpec[];
};

/** A PUT keeps any spec field it leaves out, so only displayName is required. */
export type MCPProxyUpdateSpec = Partial<MCPProxySpec> & { displayName: string };

export interface MCPProxyDocument<S = MCPProxySpec> {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "McpProxy";
  metadata: DocumentMetadata;
  spec: S;
  /** The audit fields, and the gateways each endpoint is placed on. */
  status?: DocumentStatus & { gateways?: MCPGatewayPlacement[] };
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

export interface MCPServerInfoFetchRequest {
  url?: string;
  proxyId?: string;
  auth?: UpstreamAuth;
}

export interface MCPServerInfoFetchResponse {
  serverInfo?: Record<string, unknown>;
  tools?: Record<string, unknown>[];
  resources?: Record<string, unknown>[];
  prompts?: Record<string, unknown>[];
  supportedVersions?: string[];
}

export type CreateMCPProxyPathParams = OrgPathParams;
export type DeleteMCPProxyPathParams = OrgPathParams & { proxyId: string };
export type GetMCPProxyPathParams = OrgPathParams & { proxyId: string };
export type GetProjectMCPProxyPathParams = OrgProjPathParams & { proxyId: string };
export type UpdateMCPProxyPathParams = OrgPathParams & { proxyId: string };
export type ListMCPProxiesPathParams = OrgPathParams;
export type ListAvailableMCPPoliciesPathParams = OrgPathParams;
export type ListMCPProxiesQuery = ListQuery & {
  /**
   * OpenChoreo project name. When set, the list also includes that project's
   * project-scoped MCP proxies alongside the org-level ones.
   */
  project?: string;
};
export type FetchMCPProxyServerInfoPathParams = OrgPathParams;
