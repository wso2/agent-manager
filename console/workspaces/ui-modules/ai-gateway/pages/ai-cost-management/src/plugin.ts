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
import { useUIManifest } from "@agent-management-platform/api-client";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginManifest,
} from "@agent-management-platform/types";

const orgNav = absoluteRouteMap.children.org.children;
const agentNav = orgNav.projects.children.agents.children;

/** The page the server lists in its UI manifest while cost management is on. */
const COST_PAGE = "ai-gateway/ai-cost-management";

/**
 * Reading cost management (cost:read) opens the dashboard, the cost panels and budgets, while
 * the server lists the page. Switched off (COST_MANAGEMENT_ENABLED) it does not: the menu
 * items, the agent's tab and the pages are removed, not shown locked behind a dialog.
 */
const useCostRead = () => {
  const allowed = useFeatureManagement().hasAccess("cost_read");
  const manifest = useUIManifest();
  if (!allowed) return false;
  if (manifest.isLoading) return undefined;
  return !!manifest.data?.pages.includes(COST_PAGE);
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
