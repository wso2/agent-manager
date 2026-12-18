/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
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

import type { ReactNode } from "react";
import {
  Activity,
  Bot,
  Boxes,
  CircleDollarSign,
  Cpu,
  Server,
  Settings2,
} from "@wso2/oxygen-ui-icons-react";
import { generatePath, matchPath, useLocation, useParams } from "react-router-dom";
import {
  useListProjects,
  useRouteAgent,
} from "@agent-management-platform/api-client";
import { useOrgEnvironmentsState } from "@agent-management-platform/shared-component";
import { useExternalNavItems } from "@agent-management-platform/views";
import { absoluteRouteMap } from "@agent-management-platform/types";
import type { NavigationItem, NavigationSection } from "./LeftNavigation";
import {
  usePluginAgentTabs,
  usePluginNavItemsForLevel,
  type ActivePluginNavItem,
} from "../../plugins";

// The left navigation is one fixed menu: the same items in the same places
// whether the user is at the org, inside a project or on an agent's pages.
// The shell decides which slots exist and in what order; each plugin's nav
// items name a slot (`section`) and an `order`, and their activation hooks
// decide whether they show. A section with no active items is left out.
//
// Flat slots ("main", "footer") render their items directly; the rest render
// as titled sections, collapsible unless the slot says otherwise. Items naming
// a slot the menu does not have are appended at the end, so a third-party
// plugin cannot get lost.
//
// Agent-level items are not in the menu: they are the tabs of an agent's pages
// (see useAgentTabs), contributed as `agent-tab`.
interface NavSlot {
  key: string;
  title?: string;
  icon?: ReactNode;
  /** Sections are collapsible unless this is false. */
  collapsible?: boolean;
  /** Draw a divider line above the section. */
  dividerBefore?: boolean;
  /**
   * Shows the slot as one item inside this other slot, at order, with the slot's items nested
   * under it (expanded and collapsed by its title).
   */
  parent?: string;
  order?: number;
}

const NAV_LAYOUT: NavSlot[] = [
  { key: "main" },
  // Agent management: agents, their identities and their evaluators, above the resources
  // they use.
  {
    key: "agents",
    title: "Agent management",
    icon: <Bot size={20} />,
    collapsible: false,
    dividerBefore: true,
  },
  {
    key: "resources",
    title: "Resources",
    icon: <Boxes size={20} />,
    collapsible: false,
    dividerBefore: true,
  },
  // LLM providers and the model catalog, nested under one Models item in Resources, after MCP
  // servers (20).
  { key: "models", title: "Models", icon: <Cpu size={20} />, parent: "resources", order: 30 },
  { key: "observability", title: "Observability", icon: <Activity size={20} /> },
  { key: "cost", title: "Cost", icon: <CircleDollarSign size={20} /> },
  { key: "infrastructure", title: "Infrastructure", icon: <Server /> },
  // Organization-wide settings that modules contribute, such as subscription plans.
  { key: "manage", title: "Manage", icon: <Settings2 /> },
  { key: "footer" },
];

/** Agent-level nav items passed the legacy way (externalPageModules) become agent tabs. */
const LEGACY_AGENT_LEVEL = "component";

const AGENT_OVERVIEW_PATH = absoluteRouteMap.children.org.children.projects.children.agents.path;

/** Legacy (externalPageModules) nav items shown in the fixed menu. */
const LEGACY_MENU_LEVELS = new Set(["org", "project"]);

/** generatePath, or undefined when the pattern needs a param that is missing. */
const tryGeneratePath = (
  pattern: string,
  params: Record<string, string | undefined>,
): string | undefined => {
  try {
    return generatePath(pattern, params);
  } catch {
    return undefined;
  }
};

export function useNavigationItems(): Array<
  NavigationSection | NavigationItem
> {
  const { orgId, projectId, envId } = useParams();
  const { data: projects } = useListProjects({ orgName: orgId });
  const { pathname } = useLocation();
  const externalNavItems = useExternalNavItems();
  const orgItems = usePluginNavItemsForLevel("org");
  const projectItems = usePluginNavItemsForLevel("project");

  if (!orgId) {
    return [];
  }

  // Project-scoped links outside a project go to the org's first project.
  const scopeProjectId = projectId ?? projects?.list?.[0]?.metadata.name;
  const params = { orgId, projectId: scopeProjectId, envId };

  // Inside a project its own items join the menu, each replacing the org item
  // with the same label (e.g. Events shows the project's events).
  const scopedLabels = new Set(
    projectId ? projectItems.map((item) => item.label) : [],
  );
  const items = [
    ...orgItems.filter(
      (item) => !scopedLabels.has(item.label) && !(projectId && item.orgOnly),
    ),
    ...(projectId ? projectItems : []),
  ].sort((a, b) => (a.order ?? 0) - (b.order ?? 0));

  const toNavItem = (item: ActivePluginNavItem): NavigationItem[] => {
    // Outside a project, an item with its own fallback goes there (e.g. Agents asks which
    // project); others fill the project in with the org's first one.
    const href =
      (!projectId && item.fallbackPath && tryGeneratePath(item.fallbackPath, params)) ||
      tryGeneratePath(item.route.path, params) ||
      (item.fallbackPath && tryGeneratePath(item.fallbackPath, params));
    if (!href) return [];
    return [
      {
        label: item.label,
        type: "item",
        icon: <item.icon size={20} />,
        href,
        isActive: [item.route.wildPath, ...(item.activePaths ?? [])].some(
          (pattern) => !!matchPath(pattern, pathname),
        ),
        ...(item.locked ? { locked: true } : {}),
        ...(item.requires ? { requires: item.requires } : {}),
        ...(item.dividerBefore ? { dividerBefore: true } : {}),
        ...(item.pinBottom ? { pinBottom: true } : {}),
      },
    ];
  };

  const slotEntries = (key: string) =>
    items
      .filter((item) => item.section === key)
      .flatMap((item) => toNavItem(item).map((nav) => ({ order: item.order ?? 0, nav })));

  const navigation: Array<NavigationSection | NavigationItem> = [];
  for (const slot of NAV_LAYOUT) {
    if (slot.parent) continue;
    const entries = slotEntries(slot.key);
    for (const nested of NAV_LAYOUT.filter((s) => s.parent === slot.key)) {
      const children = slotEntries(nested.key).map((entry) => entry.nav);
      if (!children.length) continue;
      entries.push({
        order: nested.order ?? 0,
        nav: {
          // Its own id: a nested item may share the group's title (Models > Models).
          id: `${nested.key}-group`,
          label: nested.title ?? nested.key,
          type: "item",
          icon: nested.icon,
          children,
        },
      });
    }
    const slotItems = entries.sort((a, b) => a.order - b.order).map((entry) => entry.nav);
    if (!slotItems.length) continue;
    if (slot.title) {
      navigation.push({
        title: slot.title,
        type: "section",
        icon: slot.icon,
        collapsible: slot.collapsible !== false,
        ...(slot.dividerBefore ? { dividerBefore: true } : {}),
        items: slotItems,
      });
    } else {
      navigation.push(...slotItems);
    }
  }
  const knownSlots = new Set(NAV_LAYOUT.map((slot) => slot.key));
  navigation.push(
    ...items
      .filter((item) => !item.section || !knownSlots.has(item.section))
      .flatMap(toNavItem),
  );

  // Nav items passed to CoreUI the legacy way (externalPageModules).
  for (const item of externalNavItems) {
    if (!LEGACY_MENU_LEVELS.has(item.level)) continue;
    const href = tryGeneratePath(item.route, params);
    if (!href) continue;
    navigation.push({
      label: item.title,
      type: "item",
      icon: item.icon,
      isActive: !!matchPath(item.route, pathname),
      href,
    });
  }
  return navigation;
}

export interface AgentTab {
  key: string;
  label: string;
  icon: ReactNode;
  href: string;
  isActive: boolean;
}

export interface AgentTabsState {
  /** The tabs, once the agent (and, for an internal agent, its environments) has loaded. */
  tabs: AgentTab[];
  /**
   * The pages the agent header frames (see AgentFrame). While the tabs are still
   * loading these are the pages the tabs will link to, so a deep link to a tab never
   * shows its own header first and then swaps. With no tabs, the overview alone.
   */
  framedPaths: string[];
}

const NO_AGENT: AgentTabsState = { tabs: [], framedPaths: [] };

/**
 * The tabs of an agent's pages: every active agent tab, in group order and then by
 * `order`, followed by agent-level nav items passed to CoreUI the legacy way
 * (externalPageModules, level "component"). Nothing outside an agent's pages.
 */
export function useAgentTabs(): AgentTabsState {
  const { orgId, projectId, agentId, envId } = useParams();
  const { data: agent, isLoading: isLoadingAgent } = useRouteAgent();
  const { environments, isLoading: isLoadingEnvironments } = useOrgEnvironmentsState(orgId);
  const { pathname } = useLocation();
  const pluginTabs = usePluginAgentTabs();
  const externalNavItems = useExternalNavItems();

  if (!(orgId && projectId && agentId)) return NO_AGENT;

  const legacyTabs = externalNavItems.filter((item) => item.level === LEGACY_AGENT_LEVEL);
  const overviewPath = generatePath(AGENT_OVERVIEW_PATH, { orgId, projectId, agentId });
  const isExternal = agent?.provisioning.type === "external";
  const loading = isLoadingAgent || (!isExternal && isLoadingEnvironments);

  if (loading) {
    // The current page, when it is one of the tabs' pages: matched by pattern, since the
    // layout doesn't see a child route's params (an environment page's :envId).
    const patterns = [
      ...pluginTabs.flatMap((tab) => [tab.route.path, tab.route.wildPath]),
      ...legacyTabs.map((item) => item.route),
    ];
    const current = pathname.replace(/\/+$/, "");
    const onTabPage = patterns.some((pattern) => !!matchPath(pattern, current));
    return {
      tabs: [],
      framedPaths: onTabPage && current !== overviewPath ? [overviewPath, current] : [overviewPath],
    };
  }

  const defaultEnv = envId ?? (environments.length > 0 ? environments[0]?.name : "");
  // An internal agent's pages need an environment; without one it has no tabs.
  if (!(isExternal || defaultEnv)) return { tabs: [], framedPaths: [overviewPath] };

  const params = { orgId, projectId, agentId, envId: defaultEnv };
  const isActive = (patterns: string[]) => patterns.some((p) => !!matchPath(p, pathname));
  const tabs: AgentTab[] = [
    ...pluginTabs.flatMap((tab): AgentTab[] => {
      const href = tryGeneratePath(tab.route.path, params);
      return href
        ? [{
            key: tab.key,
            label: tab.label,
            icon: <tab.icon size={16} />,
            href,
            isActive: isActive([tab.route.wildPath, ...(tab.activePaths ?? [])]),
          }]
        : [];
    }),
    ...legacyTabs.flatMap((item): AgentTab[] => {
      const href = tryGeneratePath(item.route, params);
      return href
        ? [{
            key: `legacy:${item.moduleName}:${item.route}`,
            label: item.title,
            icon: item.icon,
            href,
            isActive: isActive([item.route]),
          }]
        : [];
    }),
  ];
  return { tabs, framedPaths: tabs.length ? tabs.map((tab) => tab.href) : [overviewPath] };
}
