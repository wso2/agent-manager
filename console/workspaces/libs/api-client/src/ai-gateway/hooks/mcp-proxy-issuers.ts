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
  MCPProxyIssuerDocument,
  MCPProxyIssuerListResponse,
  MCPProxyIssuerPathParams,
  MCPProxyIssuersPathParams,
} from "@agent-management-platform/types";
import {
  useApiMutation,
  useApiQuery,
} from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import {
  createMCPProxyIssuer,
  deleteMCPProxyIssuer,
  getMCPProxyIssuer,
  listMCPProxyIssuers,
  updateMCPProxyIssuer,
} from "../apis/mcp-proxy-issuers";
export function useListMCPProxyIssuers(
  params: MCPProxyIssuersPathParams,
  options?: { enabled?: boolean },
) {
  const present = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyIssuerListResponse>({
    queryKey: ["mcp-proxy-issuers", params],
    queryFn: () => listMCPProxyIssuers(params, getToken),
    enabled:
      present &&
      !!params.orgName &&
      !!params.proxyId &&
      (options?.enabled ?? true),
  });
}
export function useGetMCPProxyIssuer(params: MCPProxyIssuerPathParams) {
  const present = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyIssuerDocument>({
    queryKey: ["mcp-proxy-issuer", params],
    queryFn: () => getMCPProxyIssuer(params, getToken),
    enabled:
      present && !!params.orgName && !!params.proxyId && !!params.issuerId,
  });
}
function useInvalidateIssuers() {
  const qc = useQueryClient();
  return () => {
    for (const key of [
      "mcp-proxy-issuers",
      "mcp-proxy-issuer",
      "mcp-proxy",
      "mcp-proxies",
      "identity-providers",
    ])
      void qc.invalidateQueries({ queryKey: [key] });
  };
}
export function useCreateMCPProxyIssuer() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateIssuers();
  return useApiMutation<
    MCPProxyIssuerDocument,
    unknown,
    { params: MCPProxyIssuersPathParams; body: MCPProxyIssuerDocument }
  >({
    action: { verb: "create", target: "accepted issuer" },
    mutationFn: ({ params, body }) =>
      createMCPProxyIssuer(params, body, getToken),
    onSuccess: invalidate,
  });
}
export function useUpdateMCPProxyIssuer() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateIssuers();
  return useApiMutation<
    MCPProxyIssuerDocument,
    unknown,
    { params: MCPProxyIssuerPathParams; body: MCPProxyIssuerDocument; revision?: string }
  >({
    action: { verb: "update", target: "issuer rules" },
    mutationFn: ({ params, body, revision }) =>
      updateMCPProxyIssuer(params, body, getToken, revision),
    onSuccess: invalidate,
  });
}
export function useDeleteMCPProxyIssuer() {
  const { getToken } = useAuthHooks();
  const invalidate = useInvalidateIssuers();
  return useApiMutation<void, unknown, { params: MCPProxyIssuerPathParams; revision?: string }>({
    action: { verb: "remove", target: "accepted issuer" },
    mutationFn: ({ params, revision }) => deleteMCPProxyIssuer(params, getToken, revision),
    onSuccess: invalidate,
  });
}
