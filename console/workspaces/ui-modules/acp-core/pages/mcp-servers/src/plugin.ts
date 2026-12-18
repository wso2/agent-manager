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
import { Plug, Server } from "@wso2/oxygen-ui-icons-react";
import { useFeatureManagement, useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginManifest,
  type ResourceSummaryState,
} from "@agent-management-platform/types";
import { generatePath, useParams } from "react-router-dom";
import { useListMCPServers } from "@agent-management-platform/api-client";

const orgNav = absoluteRouteMap.children.org.children;

const useMCPServersRead = () => useFeatureManagement().hasAccess("mcp_server_read");

/** The organization overview's MCP Servers card. */
const useMCPServersSummary = (): ResourceSummaryState => {
  const { orgId = "" } = useParams();
  const { canWrite } = useResourceAccess("mcp_server");
  const { data, isLoading } = useListMCPServers({ orgName: orgId }, { allProjects: true });
  const mcpServers = orgNav.mcpServers;
  return {
    count: data?.total,
    isLoading,
    actionLabel: canWrite ? "Register an MCP server" : "View MCP servers",
    to: generatePath(canWrite ? mcpServers.children.add.path : mcpServers.path, { orgId }),
  };
};

export const mcpServersPlugin: PluginManifest = {
  id: "mcp-servers",
  name: "MCP servers",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // Organization overview: the MCP Servers card.
      type: "resource-summary",
      id: "mcp-servers-summary",
      order: 30,
      title: "MCP Servers",
      description: "Tool servers your agents can use, registered once and shared.",
      icon: Server,
      alwaysShow: true,
      useSummary: useMCPServersSummary,
      useActivation: useMCPServersRead,
    },
    {
      type: "route",
      id: "page",
      level: "org",
      path: orgNav.mcpServers.path + "/*",
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.organization as ComponentType,
        })),
    },
    {
      type: "route",
      id: "project-page",
      level: "project",
      path: orgNav.projects.children.mcpServers.path + "/*",
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.project as ComponentType,
        })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "resources",
      order: 20,
      label: "MCP servers",
      icon: Plug,
      route: orgNav.mcpServers,
      useActivation: useMCPServersRead,
    },
    {
      // Same label: replaces the organization's item inside a project.
      type: "nav-item",
      id: "project-nav",
      level: "project",
      section: "resources",
      order: 20,
      label: "MCP servers",
      icon: Plug,
      route: orgNav.projects.children.mcpServers,
      useActivation: useMCPServersRead,
    },
  ],
};
