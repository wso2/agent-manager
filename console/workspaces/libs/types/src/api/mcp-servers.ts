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
  DocumentMetadata,
  ListQuery,
  ManagedDocumentStatus,
  ManagedStatus,
  OrgPathParams,
  OrgProjPathParams,
} from "./common";
import type { UpstreamAuth } from "./llm-providers";

// -----------------------------------------------------------------------------
// MCP servers: a core resource (/api/v2/mcp-servers)
// -----------------------------------------------------------------------------

/** Where the MCP server is reached; the credential is redacted on reads. */
export interface MCPServerUpstream {
  url: string;
  auth?: UpstreamAuth;
}

/** The flat MCP server the console works on; the API serves it as a document. */
export interface MCPServer {
  /** Handle (metadata.name). */
  id: string;
  name: string;
  description?: string;
  upstream: MCPServerUpstream;
  /** MCP specification versions the server supports (YYYY-MM-DD). */
  mcpSpecVersions?: string[];
  tools?: Record<string, unknown>[];
  prompts?: Record<string, unknown>[];
  resources?: Record<string, unknown>[];
  serverInfo?: Record<string, unknown>;
  /** The project the server lives in, fixed once registered. Absent for an org server. */
  projectName?: string;
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
  /** Set when a module manages the server. */
  managed?: ManagedStatus;
}

export interface MCPServerSpec {
  displayName: string;
  description?: string;
  upstream: MCPServerUpstream;
  mcpSpecVersions?: string[];
  tools?: Record<string, unknown>[];
  prompts?: Record<string, unknown>[];
  resources?: Record<string, unknown>[];
  serverInfo?: Record<string, unknown>;
}

export interface MCPServerDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "McpServer";
  metadata: DocumentMetadata;
  spec: MCPServerSpec;
  status?: ManagedDocumentStatus;
}

export interface MCPServerDocumentList {
  count?: number;
  list: MCPServerDocument[];
  pagination?: { limit?: number; offset?: number; total?: number };
}

export interface MCPServerListResponse {
  servers: MCPServer[];
  total: number;
}

/** POST /mcp-servers/fetch-server-info: probes a server before it is registered. */
export interface MCPServerInfoFetchRequest {
  url: string;
  auth?: UpstreamAuth;
}

export interface MCPServerInfoFetchResponse {
  serverInfo?: Record<string, unknown>;
  tools?: Record<string, unknown>[];
  resources?: Record<string, unknown>[];
  prompts?: Record<string, unknown>[];
  supportedVersions?: string[];
}

export type ListMCPServersPathParams = OrgPathParams;
export type ListMCPServersQuery = ListQuery & {
  /** Project name. When set, the list also includes that project's servers. */
  project?: string;
  /** Also list every project's servers. The API refuses it along with `project`. */
  allProjects?: boolean;
};
export type ListProjectMCPServersPathParams = OrgProjPathParams;
export type CreateMCPServerPathParams = OrgPathParams;
export type FetchMCPServerInfoPathParams = OrgPathParams;

export interface MCPServerPathParams extends OrgPathParams {
  mcpServerId: string | undefined;
}

export type GetMCPServerPathParams = MCPServerPathParams;
export type UpdateMCPServerPathParams = MCPServerPathParams;
export type DeleteMCPServerPathParams = MCPServerPathParams;
