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
  type CreateMCPServerPathParams,
  type DeleteMCPServerPathParams,
  type FetchMCPServerInfoPathParams,
  type GetMCPServerPathParams,
  type ListMCPServersPathParams,
  type ListMCPServersQuery,
  type MCPServer,
  type MCPServerDocument,
  type MCPServerDocumentList,
  type MCPServerInfoFetchRequest,
  type MCPServerInfoFetchResponse,
  type MCPServerListResponse,
  type MCPServerSpec,
  type UpdateMCPServerPathParams,
} from "@agent-management-platform/types";
import { encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, SERVICE_BASE } from "../../shared/utils";

const SERVERS = `${SERVICE_BASE}/mcp-servers`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1";
const KIND = "McpServer";

export async function listMCPServers(
  _params: ListMCPServersPathParams,
  query?: ListMCPServersQuery,
  getToken?: () => Promise<string>,
): Promise<MCPServerDocumentList> {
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

  const res = await httpGET(SERVERS, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createMCPServer(
  _params: CreateMCPServerPathParams,
  body: MCPServerDocument,
  getToken?: () => Promise<string>,
): Promise<MCPServerDocument> {
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(SERVERS, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getMCPServer(
  params: GetMCPServerPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPServerDocument> {
  const id = encodeRequired(params.mcpServerId, "mcpServerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${SERVERS}/${id}`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/**
 * Replaces the server's spec. The credential is kept when auth.value is left out or sent back
 * redacted, and removed with the auth block.
 */
export async function updateMCPServer(
  params: UpdateMCPServerPathParams,
  body: MCPServerDocument,
  getToken?: () => Promise<string>,
): Promise<MCPServerDocument> {
  const id = encodeRequired(params.mcpServerId, "mcpServerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(`${SERVERS}/${id}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteMCPServer(
  params: DeleteMCPServerPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.mcpServerId, "mcpServerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpDELETE(`${SERVERS}/${id}`, { token });
  if (!res.ok) throw await res.json();
}

/** Ends a module's management of the MCP server: it stays, as one users may change or delete. */
export async function detachMCPServer(
  params: DeleteMCPServerPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPServer> {
  const id = encodeRequired(params.mcpServerId, "mcpServerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(`${SERVERS}/${id}/detach`, {}, { token });
  if (!res.ok) throw await res.json();
  return mcpServerFromDocument((await res.json()) as MCPServerDocument);
}

/** Probes an MCP server for its info, tools, prompts and resources before it is registered. */
export async function fetchMCPServerInfo(
  _params: FetchMCPServerInfoPathParams,
  body: MCPServerInfoFetchRequest,
  getToken?: () => Promise<string>,
  signal?: AbortSignal,
): Promise<MCPServerInfoFetchResponse> {
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(`${SERVERS}/fetch-server-info`, body, { token, signal });
  if (!res.ok) throw await res.json();
  return res.json();
}

// The UI works on a flat server; these convert it to and from the document the API serves.

export function mcpServerFromDocument(doc: MCPServerDocument): MCPServer {
  const { metadata, spec } = doc;
  return {
    id: metadata.name,
    name: spec.displayName,
    description: spec.description,
    upstream: spec.upstream,
    mcpSpecVersions: spec.mcpSpecVersions,
    tools: spec.tools,
    prompts: spec.prompts,
    resources: spec.resources,
    serverInfo: spec.serverInfo,
    projectName: projectOf(metadata) || undefined,
    createdBy: doc.status?.createdBy,
    createdAt: metadata.creationTimestamp,
    updatedAt: doc.status?.updateTimestamp,
    managed: doc.status?.managed,
  };
}

export function mcpServerListFromDocuments(list: MCPServerDocumentList): MCPServerListResponse {
  const servers = list.list.map(mcpServerFromDocument);
  return { servers, total: list.pagination?.total ?? servers.length };
}

/** Spelled out: the flat record fields never reach the spec. */
export function documentFromMCPServer(body: MCPServer): MCPServerDocument {
  const spec: MCPServerSpec = {
    displayName: body.name,
    description: body.description,
    upstream: body.upstream,
    mcpSpecVersions: body.mcpSpecVersions,
    tools: body.tools,
    prompts: body.prompts,
    resources: body.resources,
    serverInfo: body.serverInfo,
  };
  const metadata: MCPServerDocument["metadata"] = { name: body.id };
  // The API refuses an update that leaves out the project of a project's server.
  if (body.projectName) metadata.annotations = projectAnnotations(body.projectName);
  return { apiVersion: API_VERSION, kind: KIND, metadata, spec };
}
