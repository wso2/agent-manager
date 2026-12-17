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
import {
  ChartColumnStacked,
  CircleDollarSign,
  Coins,
  Wallet,
} from "@wso2/oxygen-ui-icons-react";
import type { ComponentType } from "react";
import { useCostManagementEnabled } from "@agent-management-platform/api-client";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  type PluginManifest,
} from "@agent-management-platform/types";

const orgNav = absoluteRouteMap.children.org.children;
const agentNav = orgNav.projects.children.agents.children;

/** While cost management is on, cost:read opens the dashboard, the cost panels and budgets. */
const useCostRead = () => {
  const costManagementEnabled = useCostManagementEnabled();
  return useFeatureManagement().hasAccess("cost_read") && costManagementEnabled;
};

const loadPage = () =>
  import("./AICostManagement/AICostManagement").then((m) => ({
    default: m.AICostManagement,
  }));

export const aiCostManagementPlugin: PluginManifest = {
  id: "ai-cost-management",
  name: "Cost management",
  apiVersion: PLUGIN_API_VERSION,
  useActivation: useCostRead,
  contributions: [
    {
      type: "route",
      id: "org-page",
      level: "org",
      path: orgNav.costManagement.path + "/*",
      load: loadPage,
    },
    {
      type: "route",
      id: "project-page",
      level: "project",
      path: orgNav.projects.children.costManagement.path + "/*",
      load: loadPage,
    },
    {
      type: "route",
      id: "agent-page",
      level: "agent",
      path: agentNav.costManagement.path + "/*",
      load: () =>
        import("./AgentCost/AgentCost").then((m) => ({ default: m.AgentCost })),
    },
    {
      type: "agent-tab",
      id: "agent-cost-tab",
      group: "observability",
      order: 40,
      label: "Cost",
      icon: CircleDollarSign,
      route: agentNav.costManagement,
      useActivation: useCostRead,
    },
    // The agent overview's Cost card, in the side column beside the agent map: below
    // Evaluations and Traces (2, 3), above Agent ID (8).
    {
      type: "panel",
      id: "agent-overview-cost",
      mountPoint: PLUGIN_MOUNT_POINTS.agentOverviewEnvironment,
      order: 5,
      width: "side",
      row: "activity",
      useActivation: useCostRead,
      load: () =>
        import("./panels/AgentOverviewCostPanel").then((m) => ({
          default: m.AgentOverviewCostPanel as ComponentType,
        })),
    },
    // An LLM provider's cost, in the Overview tab of the provider's page.
    {
      type: "panel",
      id: "llm-provider-cost",
      mountPoint: PLUGIN_MOUNT_POINTS.llmProviderOverview,
      useActivation: useCostRead,
      load: () =>
        import("./panels/LLMProviderCostPanel").then((m) => ({
          default: m.LLMProviderCostPanel as ComponentType,
        })),
    },
    // Menu items for the organization and projects; an agent's pages have no menu.
    ...(["org", "project"] as const).flatMap((level) => {
      const page =
        level === "org"
          ? orgNav.costManagement
          : orgNav.projects.children.costManagement;
      return [
        {
          type: "nav-item" as const,
          id: `${level}-overview-nav`,
          useActivation: useCostRead,
          level,
          section: "cost",
          order: 10,
          label: "Dashboard",
          icon: ChartColumnStacked,
          // Only the overview itself; Budgets has its own item.
          route: { path: page.path, wildPath: page.path },
        },
        {
          type: "nav-item" as const,
          id: `${level}-budgets-nav`,
          useActivation: useCostRead,
          level,
          section: "cost",
          order: 20,
          label: "Budgets",
          icon: Wallet,
          route: page.children.budgets,
        },
        // The price catalog is the organization's. A project's menu shows the organization's
        // items, so it has an item of its own for this: it opens a page that says so and
        // links to the catalog, instead of jumping to organization level.
        {
          type: "nav-item" as const,
          id: `${level}-pricing-nav`,
          useActivation: useCostRead,
          level,
          section: "cost",
          order: 30,
          label: "Pricing catalog",
          icon: Coins,
          route: page.children.pricing,
        },
      ];
    }),
  ],
};
