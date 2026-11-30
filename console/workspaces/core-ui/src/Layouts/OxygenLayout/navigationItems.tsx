/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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
  Boxes,
  CircleDollarSign,
  ClipboardCheck as EvaluationOutline,
  IdCard,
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
import type { NavigationItem, NavigationSection } from "./LeftNavigation";
import {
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
// (see useAgentTabs), ordered by AGENT_TAB_SLOTS.
interface NavSlot {
  key: string;
  title?: string;
  icon?: ReactNode;
  /** Sections are collapsible unless this is false. */
  collapsible?: boolean;
  /** Draw a divider line above the section. */
  dividerBefore?: boolean;
}

const NAV_LAYOUT: NavSlot[] = [
  { key: "main" },
  {
    key: "resources",
    title: "Resources",
    icon: <Boxes size={20} />,
    collapsible: false,
    dividerBefore: true,
  },
  { key: "agent-identities", title: "Identity & access", icon: <IdCard /> },
  { key: "observability", title: "Observability", icon: <Activity size={20} /> },
  { key: "evaluation", title: "Evaluation", icon: <EvaluationOutline /> },
  { key: "cost", title: "Cost", icon: <CircleDollarSign size={20} /> },
  { key: "infrastructure", title: "Infrastructure", icon: <Server /> },
  // Organization-wide settings that modules contribute, such as subscription plans.
  { key: "manage", title: "Manage", icon: <Settings2 /> },
  { key: "footer" },
];

const AGENT_TAB_SLOTS = [
  "main",
  "lifecycle",
  "security",
  "observability",
  "evaluation",
  "footer",
];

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

  const navigation: Array<NavigationSection | NavigationItem> = [];
  for (const slot of NAV_LAYOUT) {
    const slotItems = items
      .filter((item) => item.section === slot.key)
      .flatMap(toNavItem);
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

/**
 * The tabs of an agent's pages: every active agent-level nav item, in sidebar
 * slot order and then item order. Empty outside an agent's pages.
 */
export function useAgentTabs(): AgentTab[] {
  const { orgId, projectId, agentId, envId } = useParams();
  const { data: agent } = useRouteAgent();
  const { environments } = useOrgEnvironmentsState(orgId);
  const { pathname } = useLocation();
  const items = usePluginNavItemsForLevel("agent");

  const defaultEnv =
    envId ?? (environments.length > 0 ? environments[0]?.name : "");
  if (
    !(orgId && projectId && agentId) ||
    !(agent?.provisioning.type === "external" || defaultEnv)
  ) {
    return [];
  }

  const params = { orgId, projectId, agentId, envId: defaultEnv };
  const rank = (section?: string) => {
    const index = AGENT_TAB_SLOTS.indexOf(section ?? "");
    return index === -1 ? AGENT_TAB_SLOTS.length : index;
  };
  return [...items]
    .sort((a, b) => rank(a.section) - rank(b.section))
    .map((item) => ({
      key: item.key,
      label: item.label,
      icon: <item.icon size={16} />,
      href: generatePath(item.route.path, params),
      isActive: [item.route.wildPath, ...(item.activePaths ?? [])].some(
        (pattern) => !!matchPath(pattern, pathname),
      ),
    }));
}
