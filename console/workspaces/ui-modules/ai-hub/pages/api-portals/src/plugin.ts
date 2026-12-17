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

// Plugin manifest. The shell imports this module eagerly, so it must not import
// the page components: they are reached only through the dynamic import() in
// each `load`, which keeps them in the package's own chunk.
import type { ComponentType } from "react";
import { Send, Store } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { useRouteAgent } from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  PLUGIN_PAGE_TABS,
  type PluginActivationState,
  type PluginManifest,
} from "@agent-management-platform/types";

const orgNav = absoluteRouteMap.children.org.children;
const agentEnv = orgNav.projects.children.agents.children.environment.children;

/**
 * The Publish tab shows for external agents (the only ones the AI Gateway serves over A2A, and
 * so the only ones the server publishes) to users who can read publications. Reads the agent in
 * the URL; the query is shared with the layout's own, so it adds no request.
 */
export function useAgentPublishActivation(): PluginActivationState {
  const canRead = useFeatureAccess("api_portal_publications_read");
  const { data: agent, isLoading } = useRouteAgent();
  if (!canRead) return false;
  if (isLoading) return undefined;
  return agent?.provisioning?.type === "external";
}
export const apiPortalsPlugin: PluginManifest = {
  id: "api-portals",
  name: "AI Hubs",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // The organization's API portal registry.
      type: "route",
      id: "page",
      level: "org",
      path: orgNav.apiPortals.path + "/*",
      load: () => import("./APIPortalsPage").then((m) => ({ default: m.OrgAPIPortals })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "infrastructure",
      order: 20,
      label: "AI Hubs",
      icon: Store,
      route: orgNav.apiPortals,
      useActivation: () => useFeatureAccess("api_portal_read"),
    },
    {
      // An MCP server's listing on one portal, under the server's own page (as the API
      // Control Plane's publish page is under its API), so Proxies stays highlighted.
      type: "route",
      id: "mcp-proxy-listing-page",
      level: "org",
      path: orgNav.mcpProxies.children.view.children.publish.path,
      load: () =>
        import("./MCPProxyListingPage/MCPProxyListingPage").then((m) => ({
          default: m.MCPProxyListingPage,
        })),
    },
    {
      // An organization MCP proxy's page, Publish tab: every AI Hub, the proxy's
      // status there and its publish actions. Its id is the tab's `?tab=` value.
      type: "page-tab",
      id: "publish",
      page: PLUGIN_PAGE_TABS.mcpProxy,
      label: "Publish",
      order: 10,
      useActivation: () => useFeatureAccess("api_portal_publications_read"),
      load: () =>
        import("./MCPProxyPublishingPanel").then((m) => ({
          default: m.MCPProxyPublishingPanel as unknown as ComponentType,
        })),
    },
    {
      // An agent's Publish tab: every AI Hub, the agent's status there and its publish
      // actions. Reachable for any agent (it says why one can't be published); only the
      // tab itself is gated.
      type: "route",
      id: "agent-publish-page",
      level: "agent",
      path: agentEnv.publish.path,
      load: () => import("./AgentPublishPage").then((m) => ({ default: m.AgentPublishPage })),
    },
    {
      // The agent's listing on one AI Hub, under its Publish tab.
      type: "route",
      id: "agent-listing-page",
      level: "agent",
      path: agentEnv.publish.children.portal.path,
      load: () =>
        import("./AgentListingPage/AgentListingPage").then((m) => ({
          default: m.AgentListingPage,
        })),
    },
    {
      type: "agent-tab",
      id: "agent-publish-tab",
      // After Credentials (security, 10), as Publish closes an MCP proxy's tabs.
      group: "security",
      order: 20,
      label: "Publish",
      icon: Send,
      route: agentEnv.publish,
      useActivation: useAgentPublishActivation,
    },
  ],
};
