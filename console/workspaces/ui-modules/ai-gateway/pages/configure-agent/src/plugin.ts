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
import { Settings } from "@wso2/oxygen-ui-icons-react";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  type PluginManifest,
} from "@agent-management-platform/types";

// Route-map shorthands (absolute paths, used for both routes and links).
const orgNav = absoluteRouteMap.children.org.children;
const agentNav = orgNav.projects.children.agents.children;

const configure = agentNav.configure;
const llmProviders = configure.children.llmProviders;

export const configureAgentPlugin: PluginManifest = {
  id: "configure-agent",
  name: "Configure agent",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      type: "panel",
      id: "agent-identity-access",
      mountPoint: PLUGIN_MOUNT_POINTS.agentIdentityAccess,
      order: 10,
      load: () =>
        import("./index").then((m) => ({
          default: m.AgentIdentityAccess as ComponentType,
        })),
    },
    {
      // Agent overview, per environment: first-run checklist while nothing is configured.
      type: "panel",
      id: "overview-setup-checklist",
      mountPoint: PLUGIN_MOUNT_POINTS.agentOverviewEnvironment,
      order: 10,
      load: () =>
        import("./index").then((m) => ({
          default: m.AgentSetupChecklist as ComponentType,
        })),
    },
    {
      // Agent overview, per environment: the agent map (interfaces, skills, LLM providers,
      // MCP servers), once the first-run checklist is done.
      type: "panel",
      id: "overview-agent-map",
      mountPoint: PLUGIN_MOUNT_POINTS.agentOverviewEnvironment,
      order: 20,
      load: () =>
        import("./index").then((m) => ({
          default: m.EnvAgentMap as ComponentType,
        })),
    },
    {
      type: "route",
      id: "page",
      level: "agent",
      path: configure.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.component as ComponentType,
        })),
    },
    {
      type: "route",
      id: "add-llm-provider-page",
      level: "agent",
      path: llmProviders.children.add.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.AddLLMProviderComponent as ComponentType,
        })),
    },
    {
      type: "route",
      id: "edit-llm-provider-page",
      level: "agent",
      path: llmProviders.children.edit.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.AddLLMProviderComponent as ComponentType,
        })),
    },
    {
      type: "route",
      id: "view-llm-provider-page",
      level: "agent",
      path: llmProviders.children.view.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.ViewLLMProviderComponent as ComponentType,
        })),
    },
    {
      type: "route",
      id: "view-mcp-server-page",
      level: "agent",
      path: configure.children.mcpProxies.children.view.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.ViewMCPServerComponent as ComponentType,
        })),
    },
    {
      type: "agent-tab",
      id: "nav",
      group: "lifecycle",
      order: 10,
      label: "Configure",
      icon: Settings,
      route: configure,
    },
  ],
};
