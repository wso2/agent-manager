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
import {
  BookOpen,
  ChartColumn,
  CircleDollarSign,
  KeyRound,
  UserRoundCog,
  Cpu,
  House,
  LayoutDashboard,
  Store,
  Tag,
} from "@wso2/oxygen-ui-icons-react";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginContribution,
  type PluginManifest,
  type PluginNavItemContribution,
} from "@agent-management-platform/types";

// Route-map shorthands (absolute paths, used for both routes and links).
const orgNav = absoluteRouteMap.children.org.children;
const agentNav = orgNav.projects.children.agents.children;

// Sidebar pages whose features aren't built yet: each gets a route showing a
// "Coming soon" page and a nav item in its sidebar slot.
interface ComingSoonEntry {
  id: string;
  label: string;
  icon: PluginNavItemContribution["icon"];
  route: { path: string; wildPath: string };
  section: string;
  order: number;
}

const COMING_SOON: ComingSoonEntry[] = [
  { id: "catalog", label: "Catalog", icon: BookOpen, route: orgNav.catalog, section: "main", order: 7 },
  { id: "credentials", label: "Credentials", icon: KeyRound, route: orgNav.credentials, section: "agent-identities", order: 40 },
  { id: "analytics", label: "Analytics", icon: ChartColumn, route: orgNav.analytics, section: "observability", order: 10 },
  { id: "token-idp-configs", label: "Token IdP configs", icon: UserRoundCog, route: orgNav.tokenIdpConfigs, section: "infrastructure", order: 30 },
  { id: "models", label: "Models", icon: Cpu, route: orgNav.models, section: "resources", order: 40 },
  { id: "budgets", label: "Budgets", icon: CircleDollarSign, route: orgNav.budgets, section: "cost", order: 10 },
  { id: "price-catalog", label: "Price catalog", icon: Tag, route: orgNav.priceCatalog, section: "cost", order: 20 },
  { id: "api-portal", label: "API Portal & AI Hub", icon: Store, route: orgNav.apiPortal, section: "infrastructure", order: 20 },
];

// Items of optional modules (Agent identities, Groups, Roles, Evaluators, and the org-wide
// Traces, Logs, Metrics and Monitors placeholders) are not listed
// here: the shell keeps the items of a module's plugin in the menu, locked, while the
// plugin is off (see PluginManifest.requires).

const comingSoonContributions = COMING_SOON.flatMap(
  (entry): PluginContribution[] => [
    {
      type: "route",
      id: `${entry.id}-page`,
      level: "org",
      path: entry.route.path,
      load: () =>
        import("./index").then((m) => ({ default: m.comingSoon(entry.label) })),
    },
    {
      type: "nav-item",
      id: `${entry.id}-nav`,
      level: "org",
      section: entry.section,
      order: entry.order,
      label: entry.label,
      icon: entry.icon,
      route: entry.route,
    },
  ],
);

export const overviewPlugin: PluginManifest = {
  id: "overview",
  name: "Overview",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      type: "route",
      id: "org-page",
      level: "org",
      index: true,
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.organization as ComponentType,
        })),
    },
    {
      type: "route",
      id: "home-page",
      level: "org",
      path: orgNav.home.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.HomePage as ComponentType,
        })),
    },
    {
      type: "route",
      id: "project-page",
      level: "project",
      index: true,
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.project as ComponentType,
        })),
    },
    {
      type: "route",
      id: "agent-page",
      level: "agent",
      index: true,
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.component as ComponentType,
        })),
    },
    {
      type: "route",
      id: "edit-project-page",
      level: "project",
      path: orgNav.projects.children.edit.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.EditProject as ComponentType,
        })),
    },
    {
      type: "route",
      id: "edit-agent-page",
      level: "agent",
      path: agentNav.edit.path,
      load: () =>
        import("./index").then((m) => ({
          default: m.EditAgent as ComponentType,
        })),
    },
    {
      type: "nav-item",
      id: "home-nav",
      level: "org",
      section: "main",
      order: 5,
      label: "Home",
      icon: House,
      route: orgNav.home,
      activePaths: [orgNav.projects.path, orgNav.projects.children.edit.path],
    },
    ...comingSoonContributions,
    {
      type: "agent-tab",
      id: "agent-nav",
      group: "main",
      order: 10,
      label: "Overview",
      icon: LayoutDashboard,
      route: {
        path: orgNav.projects.children.agents.path,
        wildPath: orgNav.projects.children.agents.path,
      },
    },
  ],
};
