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
import type { ComponentType } from "react";
import { Activity, ServerCog, Workflow } from "@wso2/oxygen-ui-icons-react";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  type PluginActivationState,
  type PluginManifest,
} from "@agent-management-platform/types";
import { useAgentSetup, useRuntimeConfig } from "@agent-management-platform/api-client";
import { comingSoon } from "@agent-management-platform/views";

const orgNav = absoluteRouteMap.children.org.children;
const observability =
  absoluteRouteMap.children.org.children.projects.children.agents.children
    .environment.children.observability;

/**
 * Whether the server's observability module is active: it says
 * where traces go and where they are read, which every contribution here needs. The UI module
 * can be on without it.
 */
export function useObservabilityModule(): PluginActivationState {
  const { data, isLoading } = useRuntimeConfig();
  if (isLoading) return undefined;
  return data?.modules?.includes("observability") ?? false;
}

/**
 * Whether a plane serves the organization, with the module active: the trace pages and the setup
 * drawer's trace steps show only then. A setup that fails to load leaves them to show their error.
 */
export function useObservabilityPlaneServes(): PluginActivationState {
  const on = useObservabilityModule();
  const { data, isError } = useAgentSetup(on === true);
  if (on !== true) return on;
  if (isError) return true;
  if (!data) return undefined;
  return data.plane !== "none";
}

export const tracesPlugin: PluginManifest = {
  id: "traces",
  name: "Traces",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // No org-wide Traces page yet: a "Coming soon" page behind a locked menu item.
      // While this plugin is off, the item instead says what to turn on.
      type: "route",
      id: "org-coming-soon-page",
      level: "org",
      path: orgNav.traces.path,
      // Imported statically: the shell already loads the views library, and a dynamic
      // import() of that whole library splits it into chunks that load in a cycle.
      load: () => Promise.resolve({ default: comingSoon("Traces") }),
    },
    {
      type: "nav-item",
      id: "org-coming-soon-nav",
      level: "org",
      section: "observability",
      order: 20,
      label: "Traces",
      icon: Activity,
      route: orgNav.traces,
      locked: true,
    },
    {
      // Agent overview, per environment: recent traces and latency, in the side column
      // beside the agent map, in one card below Evaluations (2), above Cost (5).
      type: "panel",
      id: "overview-observability",
      mountPoint: PLUGIN_MOUNT_POINTS.agentOverviewEnvironment,
      order: 3,
      width: "side",
      row: "activity",
      card: "activity-signals",
      useActivation: useObservabilityPlaneServes,
      load: () => import("./index").then((m) => ({ default: m.EnvObservabilitySection as ComponentType })),
    },
    {
      // Set up agent drawer, after the key: how to send traces with it.
      type: "panel",
      id: "setup-agent-steps",
      mountPoint: PLUGIN_MOUNT_POINTS.setupAgentSteps,
      order: 10,
      useActivation: useObservabilityPlaneServes,
      load: () => import("./index").then((m) => ({ default: m.SetupAgentStepsPanel as ComponentType })),
    },
    {
      // External agent overview headers: opens the Set up agent drawer above.
      type: "panel",
      id: "overview-setup-instrumentation",
      mountPoint: PLUGIN_MOUNT_POINTS.agentOverviewActions,
      order: 10,
      useActivation: useObservabilityPlaneServes,
      load: () =>
        import("./index").then((m) => ({
          default: m.ConfigureInstrumentationButton as ComponentType,
        })),
    },
    {
      type: "route",
      id: "page",
      level: "agent",
      path: observability.children.traces.path,
      useActivation: useObservabilityPlaneServes,
      load: () =>
        import("./Traces.Component").then((m) => ({ default: m.TracesComponent })),
    },
    {
      type: "agent-tab",
      id: "nav",
      group: "observability",
      order: 10,
      label: "Traces",
      icon: Workflow,
      route: observability.children.traces,
      useActivation: useObservabilityPlaneServes,
    },
  ],
};

export const observabilityPlanePlugin: PluginManifest = {
  id: "observability-plane",
  name: "Observability plane",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // Every user sees which plane the organization uses; only an admin changes it.
      type: "route",
      id: "page",
      level: "org",
      path: orgNav.observabilityPlane.path + "/*",
      useActivation: useObservabilityModule,
      load: () =>
        import("./index").then((m) => ({ default: m.ObservabilityPlane as ComponentType })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "infrastructure",
      order: 20,
      label: "Observability plane",
      icon: ServerCog,
      route: orgNav.observabilityPlane,
      useActivation: useObservabilityModule,
    },
  ],
};
