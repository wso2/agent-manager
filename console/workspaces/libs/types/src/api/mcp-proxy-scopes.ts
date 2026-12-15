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

import type { DocumentMetadata, DocumentStatus, OrgPathParams } from './common';

// Per-MCP-proxy scope catalog. Each scope is an action on the proxy's resource
// server and directly owns the list of tools it authorizes; the token scope
// string ("scope") is derived as "<proxy-handle>:<action>".

export interface MCPProxyScopeRequest {
  action: string;
  description?: string;
  tools?: string[];
}

export interface MCPProxyScopeUpdateRequest {
  description?: string;
  tools?: string[];
}

export interface MCPProxyScopeResponse {
  action: string;
  scope: string;
  description?: string;
  tools: string[];
  createdAt?: string;
  updatedAt?: string;
}

export interface MCPProxyScopeListResponse {
  scopes: MCPProxyScopeResponse[];
}

/**
 * The scope's desired state. metadata.name is the action, which is immutable, and `scope` is
 * the token string derived from it and the proxy's handle.
 */
export interface MCPProxyScopeSpec {
  /** Derived token scope string ("<proxy-handle>:<action>"); read only. */
  scope?: string;
  description?: string;
  /** Absent on a PUT leaves the tool list unchanged; an empty array unbinds every tool. */
  tools?: string[];
}

export interface MCPProxyScopeDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "McpProxyScope";
  metadata: DocumentMetadata;
  spec: MCPProxyScopeSpec;
  status?: DocumentStatus;
}

export interface MCPProxyScopeDocumentList {
  count?: number;
  list: MCPProxyScopeDocument[];
}

// --- Path params ---

export type MCPProxyScopesPathParams = OrgPathParams & { proxyId: string };
export type MCPProxyScopePathParams = MCPProxyScopesPathParams & { scopeAction: string };
