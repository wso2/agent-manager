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
  ChartColumn,
  House,
  LayoutDashboard,
} from "@wso2/oxygen-ui-icons-react";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginContribution,
  type PluginManifest,
  type PluginNavItemContribution,
} from "@agent-management-platform/types";

// Route-map shorthands (absolute paths, used for both routes and links).
const orgRoot = absoluteRouteMap.children.org.path;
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
  dividerBefore?: boolean;
}

const COMING_SOON: ComingSoonEntry[] = [
  // A standalone item after Credentials (3) and before Events (10), not in a section.
  {
    id: "analytics",
    label: "Analytics",
    icon: ChartColumn,
    route: orgNav.analytics,
    section: "footer",
    order: 5,
    dividerBefore: true,
  },
];

// Models are the models plugin's pages, under the Models section, so they have no placeholder here.
// Items of optional modules (Agent identities, Evaluators, and the org-wide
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
      ...(entry.dividerBefore ? { dividerBefore: true } : {}),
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
          default: m.HomePage as ComponentType,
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
      route: { path: orgRoot, wildPath: orgRoot },
      activePaths: [
        orgNav.home.wildPath,
        orgNav.projects.path,
        orgNav.projects.children.edit.path,
      ],
    },
    {
      // Inside a project, Home is the project's overview, not the org's home page:
      // it replaces the org item above (same label).
      type: "nav-item",
      id: "project-home-nav",
      level: "project",
      section: "main",
      order: 5,
      label: "Home",
      icon: House,
      route: {
        path: orgNav.projects.path,
        wildPath: orgNav.projects.path,
      },
      activePaths: [orgNav.projects.children.edit.path],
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
