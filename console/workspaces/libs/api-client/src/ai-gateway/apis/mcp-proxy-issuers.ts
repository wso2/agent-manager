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
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../../shared/utils";
import type {
  MCPProxyIssuerDocument,
  MCPProxyIssuerListResponse,
  MCPProxyIssuerPathParams,
  MCPProxyIssuersPathParams,
} from "@agent-management-platform/types";
const base = (p: MCPProxyIssuersPathParams) =>
  `${SERVICE_BASE}/mcp-proxies/${encodeRequired(p.proxyId, "proxyId")}/issuers`;
const detail = (p: MCPProxyIssuerPathParams) =>
  `${base(p)}/${encodeRequired(p.issuerId, "issuerId")}`;
type Token = () => Promise<string>;
export async function listMCPProxyIssuers(
  p: MCPProxyIssuersPathParams,
  getToken?: Token,
): Promise<MCPProxyIssuerListResponse> {
  const res = await httpGET(base(p), { token: await getToken?.() });
  if (!res.ok) throw await res.json();
  return res.json();
}
export async function getMCPProxyIssuer(
  p: MCPProxyIssuerPathParams,
  getToken?: Token,
): Promise<MCPProxyIssuerDocument> {
  const res = await httpGET(detail(p), { token: await getToken?.() });
  if (!res.ok) throw await res.json();
  return res.json();
}
export async function createMCPProxyIssuer(
  p: MCPProxyIssuersPathParams,
  body: MCPProxyIssuerDocument,
  getToken?: Token,
): Promise<MCPProxyIssuerDocument> {
  const res = await httpPOST(base(p), body, { token: await getToken?.() });
  if (!res.ok) throw await res.json();
  return res.json();
}
export async function updateMCPProxyIssuer(
  p: MCPProxyIssuerPathParams,
  body: MCPProxyIssuerDocument,
  getToken?: Token,
  revision?: string,
): Promise<MCPProxyIssuerDocument> {
  const res = await httpPUT(detail(p), body, {
    token: await getToken?.(),
    headers: revision ? { "If-Match": `"${revision}"` } : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}
export async function deleteMCPProxyIssuer(
  p: MCPProxyIssuerPathParams,
  getToken?: Token,
  revision?: string,
): Promise<void> {
  const res = await httpDELETE(detail(p), {
    token: await getToken?.(),
    headers: revision ? { "If-Match": `"${revision}"` } : undefined,
  });
  if (!res.ok) throw await res.json();
}
