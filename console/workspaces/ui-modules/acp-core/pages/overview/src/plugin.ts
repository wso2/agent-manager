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
  Activity,
  BookOpen,
  ChartColumn,
  CircleDollarSign,
  ClipboardCheck,
  IdCard,
  Shield,
  Users,
  Gauge,
  KeyRound,
  MonitorCheck,
  ScrollText,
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
import { useIsUIPageInstalled } from "@agent-management-platform/views";

// Route-map shorthands (absolute paths, used for both routes and links).
const orgNav = absoluteRouteMap.children.org.children;
const agentNav = orgNav.projects.children.agents.children;

// Sidebar pages whose features aren't built yet: each gets a route showing a
// "Coming soon" page and a nav item in its sidebar slot; `locked` shows it dimmed with a lock.
interface ComingSoonEntry {
  id: string;
  label: string;
  icon: PluginNavItemContribution["icon"];
  route: { path: string; wildPath: string };
  section: string;
  order: number;
  locked?: boolean;
}

const COMING_SOON: ComingSoonEntry[] = [
  { id: "catalog", label: "Catalog", icon: BookOpen, route: orgNav.catalog, section: "main", order: 7 },
  { id: "credentials", label: "Credentials", icon: KeyRound, route: orgNav.credentials, section: "agent-identities", order: 40 },
  { id: "analytics", label: "Analytics", icon: ChartColumn, route: orgNav.analytics, section: "observability", order: 10 },
  { id: "traces", label: "Traces", icon: Activity, route: orgNav.traces, section: "observability", order: 20, locked: true },
  { id: "logs", label: "Logs", icon: ScrollText, route: orgNav.logs, section: "observability", order: 30, locked: true },
  { id: "metrics", label: "Metrics", icon: Gauge, route: orgNav.metrics, section: "observability", order: 40, locked: true },
  { id: "monitors", label: "Monitors", icon: MonitorCheck, route: orgNav.monitors, section: "evaluation", order: 20, locked: true },
  { id: "token-idp-configs", label: "Token IdP configs", icon: UserRoundCog, route: orgNav.tokenIdpConfigs, section: "infrastructure", order: 30 },
  { id: "models", label: "Models", icon: Cpu, route: orgNav.models, section: "resources", order: 40 },
  { id: "budgets", label: "Budgets", icon: CircleDollarSign, route: orgNav.budgets, section: "cost", order: 10 },
  { id: "price-catalog", label: "Price catalog", icon: Tag, route: orgNav.priceCatalog, section: "cost", order: 20 },
];

// Items of optional server modules that the design always shows. While the page that
// provides one isn't on, a locked item stands in its place; choosing it opens a dialog on
// turning the server module on (requires: config-module). Once the page is on, its own
// item and page take over (these turn off).
//
// The check is per page, not per UI module: the server lists pages, and a module can be on
// with only some of them (observability lists traces but not evaluators).
interface ModuleItemEntry {
  id: string;
  label: string;
  icon: PluginNavItemContribution["icon"];
  route: { path: string; wildPath: string };
  section: string;
  order: number;
  /** The console page that provides the item, "<UI module>/<page plugin>". */
  pageKey: string;
  /** The server module that serves that page, as named in the server's configuration. */
  serverModule: string;
}

const MODULE_ITEMS: ModuleItemEntry[] = [
  // Agent Identity's pages are served by the server's ai-gateway module.
  {
    id: "agent-identities", label: "Agent identities", icon: IdCard,
    route: orgNav.thunderInstances.children.agents, section: "agent-identities", order: 5,
    pageKey: "agent-identity/agent-identity", serverModule: "ai-gateway",
  },
  {
    id: "groups", label: "Groups", icon: Users,
    route: orgNav.thunderInstances.children.groups, section: "agent-identities", order: 10,
    pageKey: "agent-identity/agent-identity", serverModule: "ai-gateway",
  },
  {
    id: "roles", label: "Roles", icon: Shield,
    route: orgNav.thunderInstances.children.roles, section: "agent-identities", order: 20,
    pageKey: "agent-identity/agent-identity", serverModule: "ai-gateway",
  },
  // The AI Hub's API portals page (publishing MCP servers and agents to API Portal & AI Hub
  // instances), served by the server's ai-hub module.
  {
    id: "api-portals", label: "Portals", icon: Store,
    route: orgNav.apiPortals, section: "infrastructure", order: 20,
    pageKey: "ai-hub/api-portals", serverModule: "ai-hub",
  },
  {
    id: "evaluators", label: "Evaluators", icon: ClipboardCheck,
    route: orgNav.evaluators, section: "evaluation", order: 10,
    pageKey: "ai-observability/eval", serverModule: "observability",
  },
];
// TODO(docs): give each entry a `docsPath` to the docs page on turning its server module
// on, once the docs site publishes one; until then "How to enable" opens the docs home.

/**
 * Active while the page is known not to be on; undecided while that is checked.
 *
 * TODO(per-org modules): page status is one value for the whole session. When modules can
 * be switched on per organization, key this check by the org in scope (the menu and Home
 * stay mounted across org switches).
 */
const whilePageMissing = (pageKey: string) =>
  function usePageMissing() {
    const installed = useIsUIPageInstalled(pageKey);
    return installed === undefined ? undefined : !installed;
  };

const moduleItemContributions = MODULE_ITEMS.map(
  (entry): PluginContribution => ({
    type: "nav-item",
    id: `${entry.id}-unavailable-nav`,
    level: "org",
    section: entry.section,
    order: entry.order,
    label: entry.label,
    icon: entry.icon,
    route: entry.route,
    locked: true,
    requires: { type: "config-module", module: entry.serverModule },
    useActivation: whilePageMissing(entry.pageKey),
  }),
);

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
      ...(entry.locked ? { locked: true } : {}),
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
    ...moduleItemContributions,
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
