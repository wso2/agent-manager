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

// Plugin contract for console feature modules.
//
// A plugin is described by a small manifest that the shell imports eagerly. The
// manifest holds only metadata (ids, labels, icons, route patterns) and loader
// functions; the page code itself sits behind a dynamic import() in `load`, so a
// plugin that is disabled or not activated never has its chunk requested.
//
// Keep a plugin's manifest in its own module (by convention `src/plugin.ts`,
// exported as `<package>/plugin`) and do not import page components from it, or
// the page code is pulled into the shell's main chunk.

import type { ComponentType } from "react";
import type { LLMProviderTemplateResponse } from "../api/llm-providers";
import type { MCPProxy } from "../api/mcp-proxies";
import type { MCPServer } from "../api/mcp-servers";
import type { IconType } from "../page-metadata";

/** Version of this contract. The shell rejects manifests built for another one. */
export const PLUGIN_API_VERSION = 1;

/** Where a contribution sits in the console's org > project > agent hierarchy. */
export type PluginLevel = "org" | "project" | "agent";

/**
 * Activation result: `true` turns the plugin (or contribution) on, `false`
 * turns it off, and `undefined` means "still deciding" (for example while a
 * query loads). Pending routes show a loader, pending nav items and panels stay
 * hidden.
 */
export type PluginActivationState = boolean | undefined;

/**
 * A React hook, written by the plugin developer, that decides whether the
 * plugin or one of its contributions is active.
 *
 * Because it is a hook it can use anything the console provides: route params
 * (useParams), the API client and its queries (useGetAgent, useTokenScopes,
 * useEventsEnabled, ...), feature management (useFeatureFlag, useGatewayFeatures),
 * auth, and so on. The shell calls it on every page inside the signed-in layout,
 * under the router, so params for the current org/project/agent are available.
 *
 * Rules:
 * - Name it `use...` and follow the rules of hooks.
 * - Return `undefined` while data is loading rather than guessing.
 * - Keep it cheap: it runs on every page. Prefer cached queries.
 * - If it throws, the shell treats it as inactive; it cannot break the console.
 *
 * @example
 *   // Only for agents of type agent-api, once the agent has loaded.
 *   useActivation: () => {
 *     const { orgId, projectId, agentId } = useParams();
 *     const { data: agent, isLoading } = useGetAgent({
 *       orgName: orgId, projName: projectId, agentName: agentId,
 *     });
 *     if (isLoading) return undefined;
 *     return agent?.agentType?.type === "agent-api";
 *   }
 */
export type PluginActivationHook = () => PluginActivationState;

/** Lazily loads a React component, normally through a dynamic import(). */
export type PluginComponentLoader = () => Promise<{ default: ComponentType }>;

interface PluginContributionBase {
  /** Unique within the plugin. */
  id: string;
  /**
   * Activation hook for this contribution only. It applies on top of the
   * plugin's own: the contribution is active when both are. Use it when one
   * plugin ships several pages that are gated differently.
   */
  useActivation?: PluginActivationHook;
}

/** A page mounted under a level's route. */
export interface PluginRouteContribution extends PluginContributionBase {
  type: "route";
  level: PluginLevel;
  /**
   * Where the page is mounted. Either absolute, preferably straight from
   * absoluteRouteMap (e.g. `agents.children.environment.children.observability
   * .children.metrics.path`), or relative to the level's route. Absolute paths
   * must start with the level's own path; the shell makes them relative and
   * skips (with a console warning) one that does not. Append "/*" when the
   * page owns nested routes. Omit it together with `index: true` for the
   * level's landing page (e.g. the org overview).
   */
  path?: string;
  /** The level's index route, rendered at the level's own URL. */
  index?: boolean;
  load: PluginComponentLoader;
}

/** Route pattern pair, as found in absoluteRouteMap entries. */
export interface PluginNavRoute {
  /** Absolute pattern used to build the link, e.g. "/org/:orgId/gateways". */
  path: string;
  /** Pattern matched against the current URL to highlight the item. */
  wildPath: string;
}

/**
 * What a nav item's feature needs before it can be used.
 *
 * - "config-module": a server module turned on in the server's configuration (config.yaml or
 *   the environment), e.g. Agent Identity. The item opens a dialog saying so.
 * - "ui-module": a console UI module that isn't installed. The item opens a dialog saying
 *   so. The shell sets this on the items of a plugin whose module is not installed.
 *
 * TODO(per-org modules): modules an org admin switches on per organization will need a
 * third kind that sends the user to that org's Settings page instead of the docs. Ideally
 * the server's module list says which kind each module is, so placeholders don't hardcode
 * it.
 */
export type PluginNavRequirement =
  | {
      type: "config-module";
      /** The module's display name, e.g. "Agent Identity". */
      module: string;
      /**
       * Docs page on enabling it, appended to the runtime config's docsUrl;
       * the docs home if unset.
       */
      docsPath?: string;
      /**
       * The module is on and only this page is left out of what the server serves, which
       * lists only the pages the signed-in user may open. The dialog then says the page
       * is not available (turned off, or not this user's to see), instead of sending an
       * administrator to enable a module that already is. Set by the shell.
       */
      pageOnly?: boolean;
    }
  | {
      type: "ui-module";
      /** The UI module's id, e.g. "ai-observability". */
      module: string;
      /** Its display name, e.g. "AI Observability"; the id if unset. */
      name?: string;
      /** Why it is off, from its `installation.notInstalledText`; the generic sentence if unset. */
      text?: string;
    };

/**
 * A left-navigation entry, at org or project level. An agent's own pages are tabs,
 * contributed as `agent-tab` instead.
 */
export interface PluginNavItemContribution extends PluginContributionBase {
  type: "nav-item";
  level: Exclude<PluginLevel, "agent">;
  label: string;
  icon: IconType;
  route: PluginNavRoute;
  /** Extra URL patterns that also highlight the item (e.g. an edit page). */
  activePaths?: string[];
  /**
   * Shell-defined slot to place the item in.
   *
   * The left navigation is one fixed menu that does not change with the
   * org/project scope. Org- and project-level items share it: flat slots
   * ("main" at the top, "footer" after the sections) and titled sections:
   * "agents" (Agent management) and "resources", always open, then the collapsible
   * "observability", "cost", "infrastructure" and "manage".
   * A project-level item shows only inside a project, and replaces an
   * org-level item with the same label there.
   *
   * Items without a known section are appended after everything else.
   */
  section?: string;
  /**
   * Where a project-scoped item links outside any project, e.g. a page that asks which
   * project. Without one, the shell fills a missing `:projectId` with the org's first
   * project, and hides the item when there is none.
   */
  fallbackPath?: string;
  /** Show a lock beside the item, e.g. for a feature not available yet. */
  locked?: boolean;
  /** Show the item only outside a project (e.g. Projects), not on a project's or agent's pages. */
  orgOnly?: boolean;
  /**
   * A module the item's feature needs. With a "config-module" requirement, choosing the
   * item opens a dialog explaining that the module is turned on in the server's
   * configuration (with a link to its docs) instead of opening the item's page.
   * The shell sets it on the items of a plugin that is off (see PluginManifest.requires);
   * set it yourself only on an item that is always locked.
   */
  requires?: PluginNavRequirement;
  /** Sort key within the slot; lower comes first. Defaults to 0. */
  order?: number;
  /** Draw a divider above the item. */
  dividerBefore?: boolean;
  /** Pin the item to the bottom of the navigation (e.g. Settings). */
  pinBottom?: boolean;
}

/** Where an agent tab sits: groups set the tab order, in this order. */
export const AGENT_TAB_GROUPS = [
  "main",
  "lifecycle",
  "security",
  "observability",
  "evaluation",
  "footer",
] as const;
export type AgentTabGroup = (typeof AGENT_TAB_GROUPS)[number];

/**
 * A tab on an agent's pages (Overview, Configure, Credentials, ...), shown under the
 * agent's header. Tabs are ordered by `group`, then `order`.
 */
export interface PluginAgentTabContribution extends PluginContributionBase {
  type: "agent-tab";
  label: string;
  icon: IconType;
  /** The tab's page; an `:envId` in it is filled with the environment in scope. */
  route: PluginNavRoute;
  /** Extra URL patterns that also select the tab (e.g. a page under it). */
  activePaths?: string[];
  /** Defaults to "main". */
  group?: AgentTabGroup;
  /** Sort key within the group; lower comes first. Defaults to 0. */
  order?: number;
}

/** How much of an overview row a panel takes; see PluginPanelContribution.width. */
export type PanelWidth = "full" | "half" | "main" | "side";

/**
 * A component rendered at a mount point: one of the shell's layout slots
 * (MountPoints) or a page's (PLUGIN_MOUNT_POINTS). The page decides what props
 * the component receives; see each mount point's documentation.
 */
export interface PluginPanelContribution extends PluginContributionBase {
  type: "panel";
  mountPoint: string;
  load: PluginComponentLoader;
  /** Sort key at the mount point; lower comes first. Defaults to 0. */
  order?: number;
  /**
   * Where the panel sits, at mount points that lay panels out in rows (the
   * overview sections); others ignore it. Defaults to "full".
   * - "half": half a row on wide screens, beside the next half-width panel;
   *   one without a partner takes the full row.
   * - "main" and "side": the two columns of a row, two thirds and one third.
   *   Panels with the same `row` share a row: its "main" panels stack in the
   *   main column and its "side" panels in the side column. The page gives each
   *   "side" panel its card (see `card`), so it draws none of its own. A "main"
   *   panel can grow (`flex: 1`) to the side column's height. A column with
   *   nothing to show gives its width to the other.
   */
  width?: PanelWidth;
  /**
   * The row a "main" or "side" panel belongs to, e.g. "summary". Panels of a row
   * should have neighbouring `order`s. Without it, a run of "main" panels and the
   * run of "side" panels after it share a row.
   */
  row?: string;
  /**
   * For a "side" panel: side panels that name the same card share one card, as
   * sections divided by a line, and should have neighbouring `order`s. Without it, the
   * panel has a card of its own.
   */
  card?: string;
}

/** What a resource-summary card shows, from its `useSummary` hook. */
export interface ResourceSummaryState {
  /** How many there are; leave undefined while loading or for a countless card. */
  count?: number;
  isLoading?: boolean;
  /** The card shows no count (e.g. the resource is not counted cheaply). */
  countless?: boolean;
  /** Label and absolute href of the card's link, e.g. "Add an LLM provider". */
  actionLabel: string;
  to: string;
}

/**
 * A resource card on the organization overview ("LLM Service Providers: 4").
 * The module that owns the resource contributes it. Cards for empty resources
 * are left out unless `alwaysShow` is set, and the rest rotate in a few slots.
 */
export interface PluginResourceSummaryContribution extends PluginContributionBase {
  type: "resource-summary";
  title: string;
  description: string;
  icon: IconType;
  /** Sort key; lower comes first. Defaults to 0. */
  order?: number;
  /** Show the card even when the count is 0 (something every org needs). */
  alwaysShow?: boolean;
  /**
   * React hook returning the count and the card's action. It runs in its own
   * component on the organization overview, with the router's org params
   * available; keep it cheap (one cached list query).
   */
  useSummary: () => ResourceSummaryState;
}

/**
 * An agent type offered on a project's "Add a New Agent" page (for example
 * "Externally-Hosted Agent"). The module that can create that kind of agent
 * contributes it: the shell renders the card from this data, and the card
 * leads to `route`, the type's create form, which the same plugin contributes
 * as a project-level `route`. Types sit in `order`, lowest first.
 *
 * Everything here is loaded eagerly with the manifest, so `illustration` must
 * be a light component (an icon or inline SVG), never page code.
 */
export interface PluginAgentTypeContribution extends PluginContributionBase {
  type: "agent-type";
  title: string;
  description: string;
  /** Label of the card's call to action, e.g. "Register an agent". */
  ctaLabel: string;
  illustration: ComponentType<{ width?: number; height?: number }>;
  /** The type's create form (a project-level route, absoluteRouteMap entry). */
  route: PluginNavRoute;
  /** Sort key on the page; lower comes first. Defaults to 0. */
  order?: number;
  /**
   * The create wizard's telemetry steps this choice stands for, recorded in
   * order (step_index 1, 2, ...) when the card is chosen, or when the page is
   * skipped because this is the only type. Defaults to `[id]`. Keeps funnels
   * built on the earlier multi-step wizard working.
   */
  wizardSteps?: string[];
}

/**
 * A tab a module adds to a page another module owns, for example the AI Gateway's
 * Deployment tab on an LLM provider. The page names its tab slots in PLUGIN_PAGE_TABS and
 * decides the props each tab gets. While the tab's plugin is off (its module is not on),
 * the tab stays on the page, locked, and says what to turn on, to the users its hooks let
 * see it. Tabs sit after the page's own, in `order`.
 */
export interface PluginPageTabContribution extends PluginContributionBase {
  type: "page-tab";
  /** The page's tab slot, a PLUGIN_PAGE_TABS value. */
  page: string;
  label: string;
  load: PluginComponentLoader;
  /** Sort key among the page's contributed tabs; lower comes first. Defaults to 0. */
  order?: number;
}

/** Pages that take tabs from other modules (`page-tab` contributions). */
export const PLUGIN_PAGE_TABS = {
  /** An LLM provider's page. Props: LLMProviderTabProps. */
  llmProvider: "llm-provider",
  /** The organization's Credentials page, after its own tabs. Props: CredentialsTabProps. */
  credentials: "credentials",
  /** An organization MCP proxy's page. Props: MCPProxyTabProps. */
  mcpProxy: "mcp-proxy",
  /** A Model's page. Props: ModelTabProps. */
  model: "model",
  /** A model endpoint's page. Props: ModelEndpointTabProps. */
  modelEndpoint: "model-endpoint",
  /**
   * The Catalog's agents, after its own Managed tab, such as the unmanaged agents a
   * discovery module finds. Props: CatalogAgentsTabProps.
   */
  catalogAgents: "catalog-agents",
  /** An LLM provider template's page in Settings. Props: LLMProviderTemplateTabProps. */
  llmProviderTemplate: "llm-provider-template",
  /** An MCP server's page. Props: MCPServerTabProps. */
  mcpServer: "mcp-server",
} as const;

/** What a Model's contributed tabs and Overview panels receive. */
export interface ModelTabProps {
  orgName: string;
  /** The Model's handle (metadata.name). */
  modelId: string;
}

/** What a model endpoint's contributed tabs and Overview panels receive. */
export interface ModelEndpointTabProps {
  orgName: string;
  /** The endpoint's handle (metadata.name). */
  endpointId: string;
}

/** What the Catalog's contributed agent tabs receive. */
export interface CatalogAgentsTabProps {
  orgName: string;
}

/** What an LLM provider template's contributed tabs receive. */
export interface LLMProviderTemplateTabProps {
  orgName: string;
  template: LLMProviderTemplateResponse;
  /** Why the template can't be changed (a built-in, or one a module manages); unset when it can. */
  lockReason?: string;
}

/** What an MCP server's contributed tabs receive. */
export interface MCPServerTabProps {
  orgName: string;
  server: MCPServer;
}

/** What an organization MCP proxy's contributed tabs receive. */
export interface MCPProxyTabProps {
  orgName: string;
  proxy: MCPProxy;
}

/**
 * What the Credentials page's contributed tabs receive. A tab puts its create button beside the
 * tabs with the page's TabActionsProvider slot.
 */
export interface CredentialsTabProps {
  orgName: string;
}

/** What an LLM provider's contributed tabs receive. */
export interface LLMProviderTabProps {
  orgName: string;
  /** The provider's handle or UUID, as in the URL. */
  providerId: string;
  /** Opens another of the page's tabs, by its contribution id or the page's own tab id. */
  onSelectTab?: (tabId: string) => void;
}

/** What a panel at mcpServerRegister reports to the Register an MCP Server page. */
export interface MCPServerRegisterExtension {
  /** The panel's fields are complete; Register stays disabled until they are. */
  ready: boolean;
  /** Runs once the server is registered, before the page leaves. */
  afterRegister: (server: { id: string; name: string; version?: string }) => Promise<void>;
}

/** Props for panels at PLUGIN_MOUNT_POINTS.mcpServerRegister. */
export interface MCPServerRegisterPanelProps {
  orgId: string;
  /** The project the server is registered in; absent at organization level. */
  projectId?: string;
  /** The server's name as entered on the page. */
  serverName: string;
  /** Called with the panel's step, or null when it has nothing to run. */
  onChange: (extension: MCPServerRegisterExtension | null) => void;
  /** Registering is in progress; the panel locks its fields so they match what is sent. */
  busy?: boolean;
}

/**
 * Mount points a plugin's `panel` can target, besides the shell's own layout
 * slots. Pages read panels with useExternalComponentModulesByMountPoint.
 */
export const PLUGIN_MOUNT_POINTS = {
  /** Below the agent-type cards on the "Add a New Agent" page. No props. */
  addNewAgentOptions: "add-new-agent-options",
  /**
   * An agent's overview, per environment: one section per panel, in `order`;
   * `width: "half"` panels pair up. Props: AgentOverviewPanelProps.
   */
  agentOverviewEnvironment: "agent-overview-environment",
  /** Agent identity access contributions. No props; use route-scoped agent hooks. */
  agentIdentityAccess: "agent-identity-access",
  /**
   * Buttons in the header of an externally hosted agent's map, on its overview, in
   * `order`: an action a module offers on the agent, such as setting up its traces. With
   * none, the header shows no action.
   * Props: AgentOverviewActionProps.
   */
  agentOverviewActions: "agent-overview-actions",
  /**
   * An LLM provider's Overview tab, below the provider's own details: what a module adds
   * about the provider (e.g. where the gateway serves it). Props: LLMProviderTabProps.
   */
  llmProviderOverview: "llm-provider-overview",
  /** A Model's Overview tab, below its own facts (e.g. where it runs). Props: ModelTabProps. */
  modelOverview: "model-overview",
  /** A model endpoint's Overview tab, below its own facts. Props: ModelEndpointTabProps. */
  modelEndpointOverview: "model-endpoint-overview",
  /**
   * The Register an MCP Server page's details step, below the server's fields: what a
   * module sets up along with the server (e.g. serving it through the gateway).
   * Props: MCPServerRegisterPanelProps.
   */
  mcpServerRegister: "mcp-server-register",
  /** The side column of a project's overview. Props: ProjectOverviewPanelProps. */
  projectOverviewSide: "project-overview-side",
  /**
   * The Set up agent drawer, after its API key step: what a module needs the
   * agent to do with the key, one panel after another in `order`. Props:
   * SetupAgentStepsPanelProps.
   */
  setupAgentSteps: "setup-agent-steps",
} as const;

export type PluginContribution =
  | PluginRouteContribution
  | PluginNavItemContribution
  | PluginAgentTabContribution
  | PluginPanelContribution
  | PluginAgentTypeContribution
  | PluginResourceSummaryContribution
  | PluginPageTabContribution;

export interface PluginManifest {
  /** Stable id, used in the runtime config to disable the plugin. */
  id: string;
  /** Human-readable name. */
  name: string;
  /** Must equal PLUGIN_API_VERSION. */
  apiVersion: number;
  /**
   * Plugin-wide activation hook; when it returns false no contribution is
   * active. Omit it to be always on (subject to the config's disabled list).
   */
  useActivation?: PluginActivationHook;
  /**
   * What the plugin's pages need to run. In a module that isn't core, a plugin the
   * server's modules list turns off keeps its nav items in the menu, locked; choosing one
   * opens a dialog that says this. Defaults to the plugin's module, by its display name
   * (or, when the module is on and only this plugin's pages are left out, to a message
   * that the page itself is not enabled). Set it when another server module serves the
   * plugin's pages.
   * (A plugin whose module is not installed says that instead: a "ui-module" requirement.)
   *
   * While the plugin is off its `useActivation` and its items' still run, as the
   * permission checks they are: an item shows locked only to a user who would see it
   * with the plugin on.
   *
   * While the plugin runs, setting this also locks the items, instead of hiding them,
   * when the plugin's own `useActivation` says no. Leave it unset when that hook is a
   * permission check.
   */
  requires?: PluginNavRequirement;
  contributions: PluginContribution[];
}

/**
 * A UI module: a product area of the console (for example "AI Gateway") made
 * of one or more page plugins. Modules are the unit operators turn on and off;
 * each page plugin inside can also be turned off on its own.
 *
 * In the repository a module lives in workspaces/ui-modules/<id>: the folder is
 * a package that exports this manifest, and its pages are packages under
 * workspaces/ui-modules/<id>/pages.
 */
export interface UIModuleManifest {
  /** Stable id, e.g. "ai-gateway". Used in the disabled list. */
  id: string;
  /** Display name, e.g. "AI Gateway". */
  name: string;
  /** One line on what the module provides. */
  description: string;
  /** Must equal PLUGIN_API_VERSION. */
  apiVersion: number;
  /**
   * Core modules ship with every console: always installed, and the module as
   * a whole cannot be turned off (single pages still can).
   */
  core?: boolean;
  /**
   * The server module whose operations the pages call ("ai-gateway",
   * "observability"): the pages run while it is listed in GET
   * /api/v2/config's modules, and show locked otherwise. Omit for a core
   * module.
   */
  serverModule?: string;
  /**
   * How the console tells whether the module's backend is installed. Omit for a
   * module that needs nothing beyond the console.
   */
  installation?: UIModuleInstallation;
  /** The module's page plugins. Plugin ids must be unique across modules. */
  plugins: PluginManifest[];
}

/** Whether a module's backend is present. */
export type UIModuleInstallState = "installed" | "not-installed";

/**
 * Where a module is in its install lifecycle, as the console sees it:
 * "checking" while detection runs. A module's pages show only when it is
 * installed (or still being checked, to avoid flicker).
 */
export type UIModuleInstallPhase = UIModuleInstallState | "checking";

export interface UIModuleInstallation {
  /**
   * React hook, written by the module, that detects whether the backend is
   * installed (for example from the service's /api/v2/config). Return
   * undefined while checking. Without it the module counts as installed.
   */
  useDetect?: () => UIModuleInstallState | undefined;
  /**
   * Why the module is off when `useDetect` says it is not installed, shown in place of the
   * generic "not installed" sentence when its backend is present but needs something else.
   */
  notInstalledText?: string;
}
