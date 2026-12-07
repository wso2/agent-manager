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
// `load`, which keeps them in their own chunk.
import { Gauge } from "@wso2/oxygen-ui-icons-react";
import { useRouteAgent } from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginActivationState,
  type PluginManifest,
} from "@agent-management-platform/types";
import { comingSoon } from "@agent-management-platform/views";

const orgNav = absoluteRouteMap.children.org.children;
const observability =
  absoluteRouteMap.children.org.children.projects.children.agents.children
    .environment.children.observability;

/**
 * External agents (reached through the A2A proxy) have no runtime in the
 * platform, so they get traces only: no system metrics. Reads the agent in the
 * URL; the query is shared with the layout's own agent query.
 */
function useNotExternalAgent(): PluginActivationState {
  const { data: agent, isLoading } = useRouteAgent();
  if (isLoading) return undefined;
  if (!agent) return false;
  return agent.provisioning?.type !== "external";
}

export const metricsPlugin: PluginManifest = {
  id: "metrics",
  name: "System metrics",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // No org-wide Metrics page yet: a "Coming soon" page behind a locked menu item.
      // While this plugin is off, the item instead says what to turn on.
      type: "route",
      id: "org-coming-soon-page",
      placeholder: true,
      level: "org",
      path: orgNav.metrics.path,
      // Imported statically: the shell already loads the views library, and a dynamic
      // import() of that whole library splits it into chunks that load in a cycle.
      load: () => Promise.resolve({ default: comingSoon("Metrics") }),
    },
    {
      type: "nav-item",
      id: "org-coming-soon-nav",
      placeholder: true,
      level: "org",
      section: "observability",
      order: 40,
      label: "Metrics",
      icon: Gauge,
      route: orgNav.metrics,
      locked: true,
    },
    {
      type: "route",
      id: "page",
      level: "agent",
      path: observability.children.metrics.path,
      load: () =>
        import("./Metrics.Component").then((m) => ({ default: m.MetricsComponent })),
    },
    {
      type: "agent-tab",
      id: "nav",
      group: "observability",
      order: 30,
      label: "System metrics",
      icon: Gauge,
      route: observability.children.metrics,
      useActivation: useNotExternalAgent,
    },
  ],
};
