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
import { ServerCog, Workflow } from "@wso2/oxygen-ui-icons-react";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  planeServes,
  type PluginActivationState,
  type PluginManifest,
} from "@agent-management-platform/types";
import { useAgentSetup, useRuntimeConfig } from "@agent-management-platform/api-client";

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
 * Whether a plane keeps the organization's traces, with the module active: the trace pages and the
 * setup drawer's trace steps show only then, not for a shared plane that isn't connected. A setup
 * that fails to load leaves them to show their error.
 */
export function useObservabilityPlaneServes(): PluginActivationState {
  const on = useObservabilityModule();
  const { data, isError } = useAgentSetup(on === true);
  if (on !== true) return on;
  if (isError) return true;
  if (!data) return undefined;
  return planeServes(data);
}

export const tracesPlugin: PluginManifest = {
  id: "traces",
  name: "Traces",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // Agent overview, per environment: recent traces and latency, in the side column
      // beside the agent map, in a card of its own below Evaluations (2), above Cost (5).
      type: "panel",
      id: "overview-observability",
      mountPoint: PLUGIN_MOUNT_POINTS.agentOverviewEnvironment,
      order: 3,
      width: "side",
      row: "activity",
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
  // While the module is off, the shell keeps the menu item locked and links to the setup guide.
  requires: {
    type: "config-module",
    module: "AI Observability",
    docsPath: "/guides/set-up-traces-and-evaluation/",
  },
  contributions: [
    {
      // Every user sees which plane the organization uses; only an admin changes it.
      type: "route",
      id: "page",
      level: "org",
      path: orgNav.observabilityPlane.path + "/*",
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
    },
  ],
};
