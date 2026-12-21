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

import { Box, ButtonBase, Divider, Sidebar, Tooltip } from "@wso2/oxygen-ui";
import {
  ChevronDown,
  Lock,
  PanelLeftClose,
  PanelLeftOpen,
} from "@wso2/oxygen-ui-icons-react";
import {
  Fragment,
  cloneElement,
  isValidElement,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
} from "react";
import { Link, useNavigate, type LinkProps } from "react-router-dom";
import type { PluginNavRequirement } from "@agent-management-platform/types";
import { ModuleRequiredDialog } from "@agent-management-platform/views";

export interface NavigationItem {
  /**
   * Identifies the item in the menu when its label is not unique, e.g. a "Models" group that
   * holds a "Models" page. Defaults to the label.
   */
  id?: string;
  label: string;
  icon?: ReactNode;
  href?: string;
  isActive?: boolean;
  pinBottom?: boolean;
  /** Show after the regular navigation groups, separated by a divider. */
  dividerBefore?: boolean;
  /** A short label shown next to the item, such as "NEW". */
  badge?: string;
  /** Show a lock beside the item, e.g. for a feature not available yet. */
  locked?: boolean;
  /**
   * A module the feature needs: the item opens a dialog about enabling or installing
   * it (ModuleRequiredDialog) instead of its page.
   */
  requires?: PluginNavRequirement;
  type: 'item';
  children?: NavigationItem[];
}
export interface NavigationSection {
  title: string;
  items: Array<NavigationItem>;
  icon?: ReactNode;
  type: 'section';
  // When true, the group's title toggles its items open and closed.
  collapsible?: boolean;
  /** Draw a divider line above the group. */
  dividerBefore?: boolean;
}

interface LeftNavigationProps {
  collapsed: boolean;
  /** Toggles the collapsed state from the control at the bottom of the sidebar. */
  onToggleCollapse: () => void;
  activeItem: string;
  mainItems: NavigationItem[];
  groupedItems: NavigationSection[];
}

const COLLAPSE_TOGGLE_ID = "sidebar-collapse-toggle";

/** Opacity of a locked item. */
const LOCKED_ITEM_SX = { opacity: 0.5 } as const;

// Shared by every sidebar tooltip so they all look alike.
const NAV_TOOLTIP_SLOT_PROPS = {
  tooltip: {
    sx: {
      typography: "body2",
      px: 1.5,
      py: 1,
      bgcolor: "background.default",
      color: "text.primary",
      border: 1,
      borderColor: "divider",
      borderRadius: 1,
      boxShadow: 1,
    },
  },
} as const;

/** Adds an accessible tooltip directly to a sidebar navigation link. */
function NavigationLink({ tooltip, ...props }: LinkProps & { tooltip: string }) {
  // Oxygen wraps links in a Fragment, so its built-in tooltip cannot attach
  // hover/focus handlers. Attach the tooltip directly to the router link.
  return (
    <Tooltip title={tooltip} placement="right" slotProps={NAV_TOOLTIP_SLOT_PROPS}>
      <Link {...props} />
    </Tooltip>
  );
}

/** Same tooltip as NavigationLink, for a sidebar item that isn't a link. */
function NavigationTooltip({
  tooltip,
  expanded,
  children,
}: {
  tooltip: string;
  /** Sets aria-expanded on the item button, which Sidebar.Item doesn't expose. */
  expanded?: boolean;
  children?: ReactNode;
}) {
  const content =
    expanded !== undefined && isValidElement(children)
      ? cloneElement(children as ReactElement<{ "aria-expanded"?: boolean }>, {
          "aria-expanded": expanded,
        })
      : children;
  return (
    <Tooltip title={tooltip} placement="right" slotProps={NAV_TOOLTIP_SLOT_PROPS}>
      <Box sx={{ display: "block" }}>{content}</Box>
    </Tooltip>
  );
}

/** Why the item's page is not available, for the dialog's wording. */
const requirementReason = (requires?: PluginNavRequirement) => {
  if (requires?.type === "ui-module") return "not-installed";
  return requires?.pageOnly ? "page-unavailable" : "not-enabled";
};

/** An item whose feature needs a module that isn't on or installed: it opens the dialog. */
const needsModule = (item: NavigationItem) => !!item.requires;

/** The item's id in the menu: its id, or else its label. */
export const navItemId = (item: NavigationItem): string => item.id ?? item.label;

/**
 * Renders linked leaf items with tooltips when collapsed, and parent items as
 * submenu toggles. Real anchors preserve middle-click and open-in-new-tab behavior.
 */
function renderItem(item: NavigationItem, collapsed = false) {
  const isLeaf = !item.children?.length;
  return (
    <Sidebar.Item
      id={navItemId(item)}
      key={navItemId(item)}
      // A locked item is dimmed, icon, label and lock alike.
      sx={item.locked ? LOCKED_ITEM_SX : undefined}
      // An item whose module isn't on opens the dialog (handleSelect), not a page.
      link={isLeaf && item.href && !needsModule(item) ? (
        <NavigationLink to={item.href} tooltip={collapsed ? item.label : ""} />
      ) : undefined}
    >
      <Sidebar.ItemIcon>{item.icon}</Sidebar.ItemIcon>
      <Sidebar.ItemLabel>{item.label}</Sidebar.ItemLabel>
      {item.badge && <Sidebar.ItemBadge color="primary">{item.badge}</Sidebar.ItemBadge>}
      {item.locked && !item.badge && (
        <Sidebar.ItemBadge
          sx={{
            bgcolor: "transparent",
            color: "inherit",
            "& .MuiChip-label": { display: "flex", px: 0 },
          }}
        >
          <Lock size={16} role="img" aria-label="Locked" />
        </Sidebar.ItemBadge>
      )}
      {item.children?.map((child) => renderItem(child))}
    </Sidebar.Item>
  );
}

function findParentId(items: NavigationItem[], childId: string): string | undefined {
  for (const item of items) {
    if (item.children?.some((child) => navItemId(child) === childId)) {
      return navItemId(item);
    }
    if (item.children) {
      const nestedParentId = findParentId(item.children, childId);
      if (nestedParentId) {
        return nestedParentId;
      }
    }
  }
  return undefined;
}

export const flattenWithChildren = (items: NavigationItem[]): NavigationItem[] =>
  items.flatMap((item) => [item, ...flattenWithChildren(item.children ?? [])]);

// Turns a section into a nav item with its items as children; Sidebar.Item handles expand/collapse.
export const sectionToItem = (section: NavigationSection): NavigationItem => ({
  label: section.title,
  type: 'item',
  icon: section.icon,
  children: section.items,
});

export const combineNavItems = (
  mainItems: NavigationItem[],
  groupedItems: NavigationSection[],
): NavigationItem[] => [
  ...mainItems,
  ...groupedItems.flatMap((group) => (group.collapsible ? [sectionToItem(group)] : group.items)),
];

/** Renders sidebar groups and routes selections from collapsed submenus. */
export function LeftNavigation({
  collapsed,
  onToggleCollapse,
  activeItem,
  mainItems,
  groupedItems,
}: LeftNavigationProps) {
  const topItems = mainItems.filter((item) => !item.pinBottom && !item.dividerBefore);
  const separatedItems = mainItems.filter((item) => !item.pinBottom && item.dividerBefore);
  const bottomItems = mainItems.filter((item) => item.pinBottom);
  const [expandedMenus, setExpandedMenus] = useState<Record<string, boolean>>({});
  const navigate = useNavigate();

  const allItems = useMemo(
    () => combineNavItems(mainItems, groupedItems),
    [mainItems, groupedItems],
  );
  const flatItems = useMemo(() => flattenWithChildren(allItems), [allItems]);

  // Only force-expand when activeItem itself changes, not on every allItems
  // reference change 
  const lastExpandedForRef = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (lastExpandedForRef.current === activeItem) {
      return;
    }
    lastExpandedForRef.current = activeItem;
    const parentId = findParentId(allItems, activeItem);
    if (parentId) {
      setExpandedMenus((prev) => (prev[parentId] ? prev : { ...prev, [parentId]: true }));
    }
  }, [activeItem, allItems]);

  // Collapsible groups start collapsed (the user opens the ones they need), without resetting
  // a group the user already toggled. The group holding the current page opens (see above).
  useEffect(() => {
    setExpandedMenus((prev) => {
      const next = { ...prev };
      let changed = false;
      for (const group of groupedItems) {
        if (group.collapsible && !(group.title in next)) {
          next[group.title] = false;
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  }, [groupedItems]);

  const handleToggleExpand = (id: string) => {
    setExpandedMenus((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  // Collapsed sidebars show a child item's siblings in a hover popover instead
  // of the inline expansion used when expanded, and that popover only reports
  // the clicked item's id (its label) via onSelect rather than reusing its
  // `link` element — so route it to that item's href ourselves.
  // The item whose module dialog is open, and everything else that module adds.
  const [moduleItem, setModuleItem] = useState<NavigationItem | null>(null);
  const handleSelect = (id: string) => {
    if (id === COLLAPSE_TOGGLE_ID) {
      onToggleCollapse();
      return;
    }
    const item = flatItems.find((i) => navItemId(i) === id);
    if (item && needsModule(item)) {
      setModuleItem(item);
      return;
    }
    if (item?.href) {
      navigate(item.href);
    }
  };

  const moduleRequirement = moduleItem?.requires;
  // The module is on and only this page is left out: nothing more comes with enabling it.
  const pageOnly = moduleRequirement?.type === "config-module" && !!moduleRequirement.pageOnly;
  const moduleAdds = moduleRequirement && !pageOnly
    ? flatItems
        .filter(
          (i) =>
            i.requires?.type === moduleRequirement.type &&
            i.requires.module === moduleRequirement.module &&
            !(i.requires.type === "config-module" && i.requires.pageOnly),
        )
        .map((i) => i.label)
    : [];
  // A module that is not installed is named by its UI module's display name.
  const notInstalled = moduleRequirement?.type === "ui-module" ? moduleRequirement : undefined;

  return (
    <>
    <ModuleRequiredDialog
      itemLabel={moduleItem?.label ?? null}
      module={notInstalled?.name ?? moduleRequirement?.module ?? ""}
      adds={moduleAdds}
      docsPath={moduleRequirement?.type === "config-module" ? moduleRequirement.docsPath : undefined}
      reason={requirementReason(moduleRequirement)}
      text={notInstalled?.text}
      onClose={() => setModuleItem(null)}
    />
    <Sidebar
      collapsed={collapsed}
      activeItem={activeItem}
      expandedMenus={expandedMenus}
      onSelect={handleSelect}
      onToggleExpand={handleToggleExpand}
      width={280}
    >
      <Sidebar.Nav
        // Section titles separate the groups; no divider lines between them.
        showDividers={false}
        sx={{
          "& .MuiButtonBase-root": {
            animation: "leftNavFadeIn 320ms ease-out",
          },
          "@keyframes leftNavFadeIn": {
            from: {
              opacity: 0,
              transform: "translateX(6px)",
            },
            to: {
              opacity: 1,
              transform: "translateX(0)",
            },
          },
        }}
      >
        <Sidebar.Category>{topItems.map((item) => renderItem(item, collapsed))}</Sidebar.Category>
        {groupedItems.map((group) => {
          // A collapsed sidebar hides the titles, so every item stays visible.
          const open = !group.collapsible || collapsed || expandedMenus[group.title] === true;
          return (
            <Fragment key={group.title}>
              {group.dividerBefore && <Divider sx={{ mx: 2, mb: 1 }} />}
              <Sidebar.Category>
                <Sidebar.CategoryLabel>
                  {group.collapsible ? (
                    <ButtonBase
                      onClick={() => handleToggleExpand(group.title)}
                      aria-expanded={open}
                      sx={{
                        width: "100%",
                        justifyContent: "space-between",
                        font: "inherit",
                        letterSpacing: "inherit",
                        textTransform: "inherit",
                        color: "inherit",
                        borderRadius: 0.5,
                      }}
                    >
                      {group.title}
                      <Box
                        component="span"
                        sx={{
                          display: "flex",
                          transition: "transform 150ms",
                          transform: open ? "none" : "rotate(-90deg)",
                        }}
                      >
                        <ChevronDown size={16} aria-hidden />
                      </Box>
                    </ButtonBase>
                  ) : (
                    group.title
                  )}
                </Sidebar.CategoryLabel>
                {open && group.items.map((item) => renderItem(item, collapsed))}
              </Sidebar.Category>
            </Fragment>
          );
        })}
        {/* Keeps them apart from the last group, so they don't read as its items. */}
        {separatedItems.length > 0 && <Divider sx={{ mx: 2, mb: 1 }} />}
        {separatedItems.map((item) => (
          <Sidebar.Category key={navItemId(item)}>
            {renderItem(item, collapsed)}
          </Sidebar.Category>
        ))}
      </Sidebar.Nav>
      <Sidebar.Footer>
        {bottomItems.length > 0 && (
          <>
            <Sidebar.Category>
              {bottomItems.map((item) => renderItem(item, collapsed))}
            </Sidebar.Category>
            <Divider sx={{ my: 1 }} />
          </>
        )}
        {/* A plain item rather than Sidebar.CollapseToggle, whose tooltip can't be styled. */}
        <Sidebar.Category>
          <Sidebar.Item
            id={COLLAPSE_TOGGLE_ID}
            // Shorter than the 44px default so the sidebar footer's divider lines
            // up with the page footer's top line.
            sx={{ minHeight: 36 }}
            link={<NavigationTooltip tooltip={collapsed ? "Expand" : ""} expanded={!collapsed} />}
          >
            <Sidebar.ItemIcon>
              {collapsed ? <PanelLeftOpen size={20} /> : <PanelLeftClose size={20} />}
            </Sidebar.ItemIcon>
            <Sidebar.ItemLabel>{collapsed ? "Expand" : "Collapse"}</Sidebar.ItemLabel>
          </Sidebar.Item>
        </Sidebar.Category>
      </Sidebar.Footer>
    </Sidebar>
    </>
  );
}
