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
// `load`, which keeps them in the package's own chunk.
import type { ComponentType } from "react";
import { ScanSearch } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  PLUGIN_PAGE_TABS,
  type PluginManifest,
} from "@agent-management-platform/types";

const orgNav = absoluteRouteMap.children.org.children;
const unmanagedAgent = orgNav.catalog.children.unmanagedAgent;

/** Reading the agents found needs the read permission (Agent Manager Admins, by default). */
const useFindingReadAccess = () => useFeatureAccess("shadow_ai_discovery_finding_read");

export const shadowAIDiscoveryPlugin: PluginManifest = {
  id: "shadow-ai-discovery",
  name: "Shadow AI Discovery",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // The page, with its scan and source pages below it.
      type: "route",
      id: "page",
      level: "org",
      path: orgNav.shadowAiDiscovery.path + "/*",
      load: () =>
        import("./ShadowAIDiscovery/ShadowAIDiscovery").then((m) => ({
          default: m.ShadowAIDiscovery,
        })),
    },
    {
      // Right below the Catalog, which lists the agents it finds.
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "main",
      order: 8,
      label: "Shadow AI Discovery",
      icon: ScanSearch,
      route: orgNav.shadowAiDiscovery,
      useActivation: useFindingReadAccess,
    },
    {
      // The Catalog's Unmanaged tab: the agents found that are not onboarded. Its id is the
      // tab's `?tab=` value, which the "View agents" links of this module use.
      type: "page-tab",
      id: "unmanaged",
      page: PLUGIN_PAGE_TABS.catalogAgents,
      label: "Unmanaged",
      order: 10,
      useActivation: useFindingReadAccess,
      load: () =>
        import("./UnmanagedAgent/UnmanagedAgents").then((m) => ({
          default: m.UnmanagedAgents as unknown as ComponentType,
        })),
    },
    {
      // An unmanaged agent's page, under the Catalog that lists it.
      type: "route",
      id: "unmanaged-agent",
      level: "org",
      path: unmanagedAgent.path,
      load: () =>
        import("./UnmanagedAgent/UnmanagedAgentPages").then((m) => ({
          default: m.UnmanagedAgentPage,
        })),
    },
    {
      // Onboarding an unmanaged agent as an external agent.
      type: "route",
      id: "unmanaged-agent-onboard",
      level: "org",
      path: unmanagedAgent.children.onboard.path,
      load: () =>
        import("./UnmanagedAgent/UnmanagedAgentPages").then((m) => ({
          default: m.UnmanagedAgentOnboardPage,
        })),
    },
  ],
};
