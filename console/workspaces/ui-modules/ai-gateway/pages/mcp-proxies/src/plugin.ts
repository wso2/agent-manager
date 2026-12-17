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
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  PLUGIN_PAGE_TABS,
  type PluginManifest,
} from "@agent-management-platform/types";
import { Waypoints } from "@wso2/oxygen-ui-icons-react";

// Route-map shorthands (absolute paths, used for both routes and links).
const orgNav = absoluteRouteMap.children.org.children;

/** MCP proxies are shown to users who can read them. */
const useMCPProxiesRead = () => useFeatureManagement().hasAccess("mcp_proxy_read");

/** A project's A2A proxies are shown to users who can read them. */
const useA2AProxiesRead = () => useFeatureManagement().hasAccess("a2a_proxy_read");

/** Where MCP proxies can't be read, a project's Proxies menu item opens its A2A proxies. */
const useA2AProxiesReadOnly = () => {
  const { hasAccess } = useFeatureManagement();
  return hasAccess("a2a_proxy_read") && !hasAccess("mcp_proxy_read");
};

/** Offering to create a proxy needs write access, and read to see it afterwards. */
const useMCPProxiesReadWrite = () => {
  const { hasAccess } = useFeatureManagement();
  return hasAccess("mcp_proxy_read") && hasAccess("mcp_proxy_write");
};

export const mcpProxiesPlugin: PluginManifest = {
  id: "mcp-proxies",
  name: "MCP proxies",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      type: "route",
      id: "page",
      level: "org",
      path: orgNav.mcpProxies.path + "/*",
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.organization as ComponentType,
        })),
    },
    {
      type: "route",
      id: "project-page",
      level: "project",
      path: orgNav.projects.children.mcpProxies.path + "/*",
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.project as ComponentType,
        })),
    },
    {
      type: "route",
      id: "a2a-proxies",
      level: "org",
      path: orgNav.a2aProxies.path + "/*",
      load: () =>
        import("./index").then((m) => ({ default: m.A2AProxiesOrganization as ComponentType })),
    },
    {
      type: "route",
      id: "project-a2a-proxies",
      level: "project",
      path: orgNav.projects.children.a2aProxies.path + "/*",
      useActivation: useA2AProxiesRead,
      load: () =>
        import("./index").then((m) => ({ default: m.A2AProxiesOrganization as ComponentType })),
    },
    {
      type: "panel",
      id: "route-through-gateway",
      mountPoint: PLUGIN_MOUNT_POINTS.mcpServerRegister,
      useActivation: useMCPProxiesReadWrite,
      load: () =>
        import("./index").then((m) => ({ default: m.RouteThroughGatewayPanel as ComponentType })),
    },
    {
      type: "page-tab",
      id: "proxy",
      page: PLUGIN_PAGE_TABS.mcpServer,
      label: "Proxy deployment",
      useActivation: useMCPProxiesRead,
      load: () =>
        import("./index").then((m) => ({ default: m.MCPServerProxyTab as ComponentType })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "resources",
      order: 50,
      label: "Proxies",
      icon: Waypoints,
      route: orgNav.mcpProxies,
      activePaths: [orgNav.a2aProxies.wildPath],
      useActivation: useMCPProxiesRead,
    },
    {
      // Same label: replaces the organization's item inside a project.
      type: "nav-item",
      id: "project-nav",
      level: "project",
      section: "resources",
      order: 50,
      label: "Proxies",
      icon: Waypoints,
      route: orgNav.projects.children.mcpProxies,
      activePaths: [orgNav.projects.children.a2aProxies.wildPath],
      useActivation: useMCPProxiesRead,
    },
    {
      type: "nav-item",
      id: "project-a2a-nav",
      level: "project",
      section: "resources",
      order: 50,
      label: "Proxies",
      icon: Waypoints,
      route: orgNav.projects.children.a2aProxies,
      useActivation: useA2AProxiesReadOnly,
    },
  ],
};
