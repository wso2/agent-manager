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

import { useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import type {
  CreateMCPServerPathParams,
  DeleteMCPServerPathParams,
  FetchMCPServerInfoPathParams,
  GetMCPServerPathParams,
  ListMCPServersPathParams,
  ListMCPServersQuery,
  ListProjectMCPServersPathParams,
  MCPServer,
  MCPServerInfoFetchRequest,
  MCPServerInfoFetchResponse,
  MCPServerListResponse,
  UpdateMCPServerPathParams,
} from "@agent-management-platform/types";
import {
  createMCPServer,
  deleteMCPServer,
  detachMCPServer,
  documentFromMCPServer,
  fetchMCPServerInfo,
  getMCPServer,
  listMCPServers,
  mcpServerFromDocument,
  mcpServerListFromDocuments,
  updateMCPServer,
} from "../apis/mcp-servers";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { readAllPages } from "../../shared/pagination";

export function useListMCPServers(params: ListMCPServersPathParams, query?: ListMCPServersQuery) {
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPServerListResponse>({
    queryKey: ["mcp-servers", params, query],
    queryFn: () => listMCPServers(params, query, getToken).then(mcpServerListFromDocuments),
    enabled: !!params.orgName,
  });
}

/** Every MCP server in the organization, read page by page. */
export function useListAllMCPServers(params: ListMCPServersPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPServerListResponse>({
    queryKey: ["mcp-servers", params, "all"],
    queryFn: () =>
      readAllPages(async (limit, offset) => {
        const page = await listMCPServers(params, { limit, offset }, getToken);
        return { items: page.list, total: page.pagination?.total };
      }).then((list) => mcpServerListFromDocuments({ list, pagination: { total: list.length } })),
    enabled: !!params.orgName,
  });
}

/**
 * The MCP servers a listing page shows: in a project, the organization's and the project's;
 * without one, the organization's and every project's.
 */
export function useListScopedMCPServers(params: ListProjectMCPServersPathParams) {
  const { getToken } = useAuthHooks();
  const scope = params.projName ? { project: params.projName } : { allProjects: true };
  return useApiQuery<MCPServerListResponse>({
    queryKey: ["mcp-servers", params, "scoped"],
    queryFn: () =>
      readAllPages(async (limit, offset) => {
        const page = await listMCPServers(params, { limit, offset, ...scope }, getToken);
        return { items: page.list, total: page.pagination?.total };
      }).then((list) => mcpServerListFromDocuments({ list, pagination: { total: list.length } })),
    enabled: !!params.orgName,
  });
}

/** A project's own MCP servers, without the organization's, which the API lists along with them. */
export function useListProjectMCPServers(params: ListProjectMCPServersPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPServerListResponse>({
    queryKey: ["mcp-servers", params, "project"],
    queryFn: async () => {
      const list = await readAllPages(async (limit, offset) => {
        const query = { limit, offset, project: params.projName };
        const page = await listMCPServers(params, query, getToken);
        return { items: page.list, total: page.pagination?.total };
      });
      const servers = mcpServerListFromDocuments({ list }).servers.filter(
        (s) => s.projectName === params.projName,
      );
      return { servers, total: servers.length };
    },
    enabled: !!params.orgName && !!params.projName,
  });
}

export function useGetMCPServer(params: GetMCPServerPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPServer>({
    queryKey: ["mcp-server", params],
    queryFn: () => getMCPServer(params, getToken).then(mcpServerFromDocument),
    enabled: !!params.orgName && !!params.mcpServerId,
  });
}

export function useCreateMCPServer() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    MCPServer,
    unknown,
    { params: CreateMCPServerPathParams; body: MCPServer }
  >({
    action: { verb: "create", target: "mcp server" },
    mutationFn: ({ params, body }) =>
      createMCPServer(params, documentFromMCPServer(body), getToken).then(mcpServerFromDocument),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-servers"] });
    },
  });
}

export function useUpdateMCPServer() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    MCPServer,
    unknown,
    { params: UpdateMCPServerPathParams; body: MCPServer }
  >({
    action: { verb: "update", target: "mcp server" },
    mutationFn: ({ params, body }) =>
      updateMCPServer(params, documentFromMCPServer(body), getToken).then(mcpServerFromDocument),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-servers"] });
      queryClient.invalidateQueries({ queryKey: ["mcp-server"] });
      // Proxies show their server's upstream and tools.
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy"] });
    },
  });
}

export function useDeleteMCPServer() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteMCPServerPathParams>({
    action: { verb: "delete", target: "mcp server" },
    mutationFn: (params) => deleteMCPServer(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-servers"] });
    },
  });
}

/** Ends a module's management of a resource it manages, for an administrator. */
export function useDetachMCPServer() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<MCPServer, unknown, DeleteMCPServerPathParams>({
    action: { verb: "detach", target: "mcp server" },
    mutationFn: (params) => detachMCPServer(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-servers"] });
      queryClient.invalidateQueries({ queryKey: ["mcp-server"] });
    },
  });
}

/** Probes a server before it is registered; nothing is cached. */
export function useFetchMCPServerInfo() {
  const { getToken } = useAuthHooks();
  return useApiMutation<
    MCPServerInfoFetchResponse,
    unknown,
    {
      params: FetchMCPServerInfoPathParams;
      body: MCPServerInfoFetchRequest;
      // Aborts the probe, so a superseded one frees its server-side slot.
      signal?: AbortSignal;
    }
  >({
    mutationFn: ({ params, body, signal }) => fetchMCPServerInfo(params, body, getToken, signal),
    showSuccess: false,
  });
}
