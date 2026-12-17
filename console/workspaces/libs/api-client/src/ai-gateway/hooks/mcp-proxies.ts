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
import {
  projectOf,
  type CreateMCPProxyPathParams,
  type DeleteMCPProxyPathParams,
  type GetMCPProxyPathParams,
  type GetProjectMCPProxyPathParams,
  type ListMCPProxiesPathParams,
  type ListMCPProxiesQuery,
  type ListProjectMCPProxiesPathParams,
  type MCPProxy,
  type MCPProxyListResponse,
  type ProjectMCPProxy,
  type UpdateMCPProxyPathParams,
} from "@agent-management-platform/types";
import {
  createMCPProxy,
  deleteMCPProxy,
  documentFromProxy,
  getMCPProxy,
  getProjectMCPProxy,
  hydrateProxyFromServer,
  listMCPProxies,
  proxyFromDocument,
  proxyListFromDocuments,
  updateDocumentFromProxy,
  updateMCPProxy,
} from "../apis/mcp-proxies";
import { getMCPServer, mcpServerFromDocument } from "../../acp-core/apis/mcp-servers";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { readAllPages } from "../../shared/pagination";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { POLL_INTERVAL, transitionRefetchInterval } from "../../shared/utils";

/** The code the API answers deleting an imported proxy that its gateway still runs. */
const ARTIFACT_DEPLOYED = "ARTIFACT_DEPLOYED";

export function useListMCPProxies(
  params: ListMCPProxiesPathParams,
  query?: ListMCPProxiesQuery,
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyListResponse>({
    queryKey: ["mcp-proxies", params, query],
    queryFn: () => listMCPProxies(params, query, getToken).then(proxyListFromDocuments),
    enabled: gatewayPresent && !!params.orgName,
  });
}

/** Every MCP proxy in the organization, read page by page. */
export function useListAllMCPProxies(params: ListMCPProxiesPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyListResponse>({
    queryKey: ["mcp-proxies", params, "all"],
    queryFn: () =>
      readAllPages(async (limit, offset) => {
        const page = await listMCPProxies(params, { limit, offset }, getToken);
        return { items: page.list, total: page.pagination?.total };
      }).then((list) => proxyListFromDocuments({ list, pagination: { total: list.length } })),
    enabled: gatewayPresent && !!params.orgName,
  });
}

/**
 * The MCP proxies a listing page shows: in a project, the organization's and the project's;
 * without one, the organization's and every project's.
 */
export function useListScopedMCPProxies(params: ListProjectMCPProxiesPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  const scope = params.projName ? { project: params.projName } : { allProjects: true };
  return useApiQuery<MCPProxyListResponse>({
    queryKey: ["mcp-proxies", params, "scoped"],
    queryFn: () =>
      readAllPages(async (limit, offset) => {
        const page = await listMCPProxies(params, { limit, offset, ...scope }, getToken);
        return { items: page.list, total: page.pagination?.total };
      }).then((list) => proxyListFromDocuments({ list, pagination: { total: list.length } })),
    enabled: gatewayPresent && !!params.orgName,
  });
}

/** A project's own MCP proxies, without the organization's, which the API lists along with them. */
export function useListProjectMCPProxies(params: ListProjectMCPProxiesPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyListResponse>({
    queryKey: ["mcp-proxies", params, "project"],
    queryFn: async () => {
      const list = await readAllPages(async (limit, offset) => {
        const query = { limit, offset, project: params.projName };
        const page = await listMCPProxies(params, query, getToken);
        return { items: page.list, total: page.pagination?.total };
      });
      const own = list.filter((doc) => projectOf(doc.metadata) === params.projName);
      return proxyListFromDocuments({ list: own, pagination: { total: own.length } });
    },
    enabled: gatewayPresent && !!params.orgName && !!params.projName,
  });
}

export function useCreateMCPProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    MCPProxy,
    unknown,
    { params: CreateMCPProxyPathParams; body: MCPProxy }
  >({
    action: { verb: "create", target: "mcp proxy" },
    mutationFn: ({ params, body }) =>
      createMCPProxy(params, documentFromProxy(body), getToken).then(proxyFromDocument),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxies"] });
    },
  });
}

/**
 * The proxy, each endpoint carrying (read only) the upstream, capabilities and MCP versions of
 * the MCP server it fronts.
 */
export function useGetMCPProxy(
  params: GetMCPProxyPathParams,
  /** Re-read the proxy while a gateway is still deploying it. */
  options?: { watchPlacement?: boolean },
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxy>({
    queryKey: ["mcp-proxy", params],
    queryFn: async () => {
      const proxy = proxyFromDocument(await getMCPProxy(params, getToken));
      if (!proxy.mcpServer) return proxy;
      // The proxy is readable without its server (mcp_proxy:read alone, or a transient
      // failure): serve it as it is, and say its server could not be read.
      try {
        const server = await getMCPServer(
          { orgName: params.orgName, mcpServerId: proxy.mcpServer },
          getToken,
        );
        return hydrateProxyFromServer(proxy, mcpServerFromDocument(server));
      } catch {
        return { ...proxy, mcpServerUnreadable: true };
      }
    },
    enabled: gatewayPresent && !!params.orgName && !!params.proxyId,
    refetchInterval: (q) =>
      options?.watchPlacement &&
      q.state.data?.endpoints?.some((endpoint) =>
        endpoint.placements?.some((p) => transitionRefetchInterval(p) !== false),
      )
        ? POLL_INTERVAL
        : false,
  });
}

/** A project-owned proxy from its project route; off until org, project and proxy are known. */
export function useGetProjectMCPProxy(params: GetProjectMCPProxyPathParams) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<ProjectMCPProxy>({
    queryKey: ["project-mcp-proxy", params],
    queryFn: () => getProjectMCPProxy(params, getToken),
    enabled: gatewayPresent && !!params.orgName && !!params.projName && !!params.proxyId,
  });
}

export function useUpdateMCPProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    MCPProxy,
    unknown,
    { params: UpdateMCPProxyPathParams; body: MCPProxy }
  >({
    action: { verb: "update", target: "mcp proxy" },
    mutationFn: ({ params, body }) =>
      updateMCPProxy(params, updateDocumentFromProxy(params.proxyId, body), getToken)
        .then(proxyFromDocument),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxies"] });
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy"] });
    },
  });
}

export function useDeleteMCPProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteMCPProxyPathParams>({
    action: { verb: "delete", target: "mcp proxy" },
    // The server's reason is too long for the one-line snackbar, so say what to do instead.
    errorMessage: (error) =>
      (error as { body?: { code?: unknown } } | null)?.body?.code === ARTIFACT_DEPLOYED
        ? "Deployed on its gateway: remove it there first"
        : undefined,
    mutationFn: (params) => deleteMCPProxy(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxies"] });
    },
  });
}
