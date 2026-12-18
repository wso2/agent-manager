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

import type { MCPProxy, MCPProxyEndpoint } from "@agent-management-platform/types";

// Default for a brand-new endpoint (no prior config) — matches upstream's
// long-standing default (AddMCPProxyForm on main hardcodes the same shape):
// every new proxy requires an X-API-Key header until an admin deliberately
// changes it.
export const DEFAULT_ENDPOINT_SECURITY = {
  enabled: true,
  apiKey: {
    enabled: true,
    key: "X-API-Key",
    in: "header" as const,
  },
};

// The auth-type rule lives in shared-component so the agent creation and
// configuration pages derive their runtime variables from the same definition
// this page renders. Re-exported here for existing importers.
export {
  CAPABILITY_SECTION_KEY,
  getCapabilityId,
  isToolBlockedByAcl,
  parseAclSection,
  type CapabilityKind,
} from "@agent-management-platform/shared-component";
export {
  getAuthenticationTypeLabel,
  isAPIKeySecurityEnabled,
  resolveAuthenticationType,
  type AuthenticationType,
} from "@agent-management-platform/shared-component";

/**
 * The single endpoint a new proxy is created with: its MCP server, served on the picked
 * gateways (by handle). Timeouts, security and policies are changed on the proxy's page.
 */
export function newProxyEndpoint(gateways: string[]): MCPProxyEndpoint {
  return { id: "endpoint-1", security: DEFAULT_ENDPOINT_SECURITY, gateways };
}

/** A gateway placement's state as the chips show it: DEPLOYING reads "Deploying". */
export function placementStatusLabel(status: string | undefined): string | undefined {
  if (!status) return undefined;
  const lower = status.toLowerCase();
  return lower.charAt(0).toUpperCase() + lower.slice(1);
}

/** The colour of a gateway placement's state chip. */
export function placementStatusColor(
  status: string | undefined,
): "success" | "error" | "info" | "default" {
  if (status === "DEPLOYED") return "success";
  if (status === "FAILED") return "error";
  if (!status || status.endsWith("ING")) return "info";
  return "default";
}

/**
 * The URL clients reach the proxy at on a gateway, built as the service does
 * (buildMCPProxyURL): the proxy's own host when it has one, else the gateway's. A project
 * proxy's context is relative to its project, so it is served at /<project><context>.
 */
export function mcpProxyUrl(
  proxy: Pick<MCPProxy, "context" | "vhost" | "projectName">,
  gatewayVhost: string | undefined,
): string | undefined {
  const host = proxy.vhost?.trim() || gatewayVhost?.trim();
  if (!host) return undefined;
  const base = (host.includes("://") ? host : `https://${host}`).replace(/\/+$/, "");
  const context = (proxy.context ?? "").trim();
  const path = proxy.projectName
    ? `/${proxy.projectName}/${context.replace(/^\//, "")}`
    : context;
  return `${base}${path.replace(/\/+$/, "")}/mcp`;
}
