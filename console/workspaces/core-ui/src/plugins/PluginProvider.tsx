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

// Plugin host.
//
// Two halves:
// - PluginProvider (in GlobalProviders) knows which plugins are installed and
//   not disabled by config, and holds the latest activation state of each.
// - PluginActivators (inside the signed-in layout route) runs each plugin's
//   activation hook in its own tiny component and reports the result back.
//
// Hooks run in their own components, not in a loop, so every plugin's hook has
// a stable call order, can use any other hook (router params, API queries,
// auth, feature management), and is isolated by an error boundary.

import {
  Component,
  createContext,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ComponentType,
  type LazyExoticComponent,
  type ReactNode,
} from "react";
import {
  absoluteRouteMap,
  AGENT_TAB_GROUPS,
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  type PluginActivationHook,
  type PluginActivationState,
  type PluginComponentLoader,
  type PluginLevel,
  type PluginManifest,
  type PluginNavItemContribution,
  type PluginNavRequirement,
  type PluginRouteContribution,
  type PluginAgentTabContribution,
  type PluginPageTabContribution,
  type PluginPanelContribution,
  type UIModuleInstallPhase,
  type UIModuleManifest,
} from "@agent-management-platform/types";
import {
  AgentTypesProvider,
  ModuleRequiredPage,
  ExternalModuleProvider,
  PageTabsProvider,
  type PageTabOption,
  ResourceSummariesProvider,
  type ResourceSummaryOption,
  UIModuleStatusProvider,
  type AgentTypeOption,
  type ExternalComponentModule,
  type ExternalModule,
  type UIModuleStatusMap,
} from "@agent-management-platform/views";
import { matchPath, useLocation, useParams } from "react-router-dom";
import { moduleSetupHref } from "../pages/ModuleManager/routes";
import { useRuntimeConfig } from "@agent-management-platform/api-client";

export interface ActivePluginRoute {
  key: string;
  level: PluginLevel;
  path?: string;
  index?: boolean;
  /** `undefined` while the plugin's activation hooks are still deciding. */
  state: PluginActivationState;
  /**
   * Set when the route's plugin is off: Component is then the page saying that this is
   * what to turn on, not the plugin's own page.
   */
  requires?: PluginNavRequirement;
  Component: LazyExoticComponent<ComponentType>;
}

export interface ActivePluginNavItem extends PluginNavItemContribution {
  key: string;
  pluginId: string;
}

export interface ActivePluginAgentTab extends PluginAgentTabContribution {
  key: string;
  pluginId: string;
}

interface ActivationProbeSpec {
  key: string;
  useActivation: PluginActivationHook;
}

interface OffPlugin {
  plugin: PluginManifest;
  /** What a user choosing one of its locked items is told to turn on. */
  requires: PluginNavRequirement;
}

interface CatalogEntry {
  module: UIModuleManifest;
  plugins: PluginManifest[];
}

interface PluginHostValue {
  /** Valid modules and their valid plugins, enabled or not. */
  catalog: CatalogEntry[];
  /** Plugins that are enabled by config, in installed modules, and therefore run. */
  plugins: PluginManifest[];
  /**
   * Plugins of non-core modules that do not run: turned off by the server's modules list, or in a
   * module that isn't installed. Their nav items stay in the menu, locked.
   */
  offPlugins: OffPlugin[];
  probes: ActivationProbeSpec[];
  states: Record<string, PluginActivationState>;
  report: (key: string, state: PluginActivationState) => void;
  /** Each module's install phase (detection plus setup-page changes). */
  phases: Record<string, UIModuleInstallPhase>;
  /** Install phases set on setup pages; in memory only for now. */
  installOverrides: Record<string, UIModuleInstallPhase>;
  setInstallPhase: (moduleId: string, phase: UIModuleInstallPhase | undefined) => void;
  /** Modules and "<module>/<plugin>" keys the server's modules list turns off. */
  disabled: Set<string>;
  /** True until the server's modules list has loaded: non-core plugins wait for it. */
  manifestPending: boolean;
  /** Ids of plugins of non-core modules (which the server's modules list decides). */
  gatedPlugins: Set<string>;
  setServerModules: (modules: ServerModules) => void;
}

/**
 * The server modules that are on (GET /api/v1/config): undefined while it loads. When it
 * cannot be read the set is CONFIG_UNREADABLE (empty), so only core modules show.
 */
type ServerModules = Set<string> | undefined;

/**
 * Stands for a modules list that could not be read. Nothing is known about the optional
 * modules then, so none of their pages show: not even locked, which would wrongly say
 * they are not enabled.
 */
const CONFIG_UNREADABLE: Set<string> = new Set();

const PluginHostContext = createContext<PluginHostValue>({
  catalog: [],
  plugins: [],
  offPlugins: [],
  probes: [],
  states: {},
  report: () => {},
  phases: {},
  installOverrides: {},
  setInstallPhase: () => {},
  disabled: new Set(),
  manifestPending: false,
  gatedPlugins: new Set(),
  setServerModules: () => {},
});

// lazy() must return the same component on every render, or React remounts the
// page each time. Cache per loader function: manifests are module constants, so
// the loader is a stable identity.
const lazyCache = new WeakMap<
  PluginComponentLoader,
  LazyExoticComponent<ComponentType>
>();
function lazyFor(load: PluginComponentLoader) {
  let component = lazyCache.get(load);
  if (!component) {
    component = lazy(load);
    lazyCache.set(load, component);
  }
  return component;
}

/** The plugin's menu item or agent tab whose page the URL is on, the most specific one. */
function labelAt(plugin: PluginManifest, pathname: string): string | undefined {
  let best: { label: string; length: number } | undefined;
  for (const c of plugin.contributions) {
    if (c.type !== "nav-item" && c.type !== "agent-tab") continue;
    const { path } = c.route;
    if (!matchPath({ path, end: false }, pathname)) continue;
    if (!best || path.length > best.length) best = { label: c.label, length: path.length };
  }
  return best?.label;
}

/**
 * The page shown at a route whose plugin is off: it says what to turn on. Titled by the
 * plugin's menu item (or agent tab) for the URL, else by the plugin. One component per
 * route and requirement, so a route whose requirement changes (its module is uninstalled,
 * the modules list is read again) gets the page for the new one.
 */
const requiredPageCache = new WeakMap<
  PluginRouteContribution,
  Map<string, LazyExoticComponent<ComponentType>>
>();
function requiredPageFor(
  plugin: PluginManifest,
  route: PluginRouteContribution,
  requires: PluginNavRequirement,
) {
  let pages = requiredPageCache.get(route);
  if (!pages) {
    pages = new Map();
    requiredPageCache.set(route, pages);
  }
  const cacheKey = JSON.stringify(
    requires.type === "config-module"
      ? [requires.type, requires.module, requires.docsPath, !!requires.pageOnly]
      : [requires.type, requires.module, requires.name],
  );
  let component = pages.get(cacheKey);
  if (!component) {
    const Page = () => {
      const { orgId } = useParams();
      const { pathname } = useLocation();
      const title = labelAt(plugin, pathname) ?? plugin.name;
      return requires.type === "config-module" ? (
        <ModuleRequiredPage
          title={title}
          module={requires.module}
          docsPath={requires.docsPath}
          reason={requires.pageOnly ? "page-unavailable" : "not-enabled"}
        />
      ) : (
        <ModuleRequiredPage
          title={title}
          module={requires.name ?? requires.module}
          reason="not-installed"
          setupHref={moduleSetupHref(orgId, requires.module)}
        />
      );
    };
    component = lazy(() => Promise.resolve({ default: Page }));
    pages.set(cacheKey, component);
  }
  return component;
}

const panelCache = new WeakMap<
  PluginPanelContribution | PluginPageTabContribution,
  ExternalComponentModule["component"]
>();
function panelComponentFor(panel: PluginPanelContribution | PluginPageTabContribution) {
  let component = panelCache.get(panel);
  if (!component) {
    const Lazy = lazyFor(panel.load) as ComponentType<Record<string, unknown>>;
    // Panels sit inside existing layouts, so they render nothing while loading
    // rather than a full-page spinner.
    component = function PluginPanel(props: Record<string, unknown>) {
      return (
        <Suspense fallback={null}>
          <Lazy {...props} />
        </Suspense>
      );
    };
    panelCache.set(panel, component);
  }
  return component;
}

function warn(message: string) {
  // eslint-disable-next-line no-console -- surface bad modules to the operator
  console.warn(`[ui-modules] ${message}`);
}

/** Drops modules and plugins that cannot be used, and says why on the console. */
function buildCatalog(modules: UIModuleManifest[]): CatalogEntry[] {
  const seenModules = new Set<string>();
  const seenPlugins = new Set<string>();
  const catalog: CatalogEntry[] = [];
  for (const module of modules) {
    if (module.apiVersion !== PLUGIN_API_VERSION) {
      warn(
        `Module "${module.id}" targets plugin API ${module.apiVersion}, ` +
          `the console supports ${PLUGIN_API_VERSION}; skipping it.`,
      );
      continue;
    }
    if (seenModules.has(module.id)) {
      warn(`Duplicate module id "${module.id}"; skipping the later one.`);
      continue;
    }
    seenModules.add(module.id);
    const plugins = module.plugins.filter((plugin) => {
      if (plugin.apiVersion !== PLUGIN_API_VERSION) {
        warn(
          `Plugin "${module.id}/${plugin.id}" targets plugin API ${plugin.apiVersion}, ` +
            `the console supports ${PLUGIN_API_VERSION}; skipping it.`,
        );
        return false;
      }
      if (seenPlugins.has(plugin.id)) {
        warn(`Duplicate plugin id "${plugin.id}" in "${module.id}"; skipping it.`);
        return false;
      }
      seenPlugins.add(plugin.id);
      return true;
    });
    catalog.push({ module, plugins });
  }
  return catalog;
}

/** Key for a plugin in the disabled list: "<module>/<plugin>". */
export const pluginKey = (moduleId: string, pluginId: string) => `${moduleId}/${pluginId}`;

/**
 * The UI modules whose server module is off: each such module, and every page of it.
 * Core modules are always on.
 */
function manifestDisabled(catalog: CatalogEntry[], modulesOn: ServerModules): Set<string> {
  const disabled = new Set<string>();
  if (!modulesOn) return disabled;
  for (const { module, plugins } of catalog) {
    if (module.core || modulesOn.has(module.serverModule ?? module.id)) continue;
    disabled.add(module.id);
    for (const plugin of plugins) disabled.add(pluginKey(module.id, plugin.id));
  }
  return disabled;
}

function moduleEnabledByConfig(disabled: Set<string>, moduleId: string) {
  return !disabled.has(moduleId);
}

function pluginEnabledByConfig(disabled: Set<string>, moduleId: string, pluginId: string) {
  return !disabled.has(pluginKey(moduleId, pluginId)) && !disabled.has(pluginId);
}

/** Probe key for a module's install detection hook. */
const installKey = (moduleId: string) => `install:${moduleId}`;

function installPhaseOf(
  module: UIModuleManifest,
  states: Record<string, PluginActivationState>,
  installOverrides: Record<string, UIModuleInstallPhase>,
  manifestPending: boolean,
): UIModuleInstallPhase {
  if (module.core) return "installed";
  if (manifestPending) return "checking";
  const override = installOverrides[module.id];
  if (override) return override;
  if (!module.installation?.useDetect) return "installed";
  const detected = states[installKey(module.id)];
  if (detected === undefined) return "checking";
  return detected ? "installed" : "not-installed";
}

/**
 * What a plugin the server's modules list turns off asks for: the module its `requires`
 * names, else its own module. The manifest lists only the pages the user may open, so
 * when that module is on anyway the page is marked `pageOnly`: it is turned off or not
 * this user's to see, and enabling the module would change nothing.
 */
function unlistedRequirement(
  plugin: PluginManifest,
  module: UIModuleManifest,
  moduleListed: boolean,
  namesOn: Set<string>,
): PluginNavRequirement {
  const declared = plugin.requires;
  if (declared && declared.type !== "config-module") return declared;
  const name = declared?.module ?? module.name;
  const moduleOn = declared ? namesOn.has(name) : moduleListed;
  return {
    type: "config-module",
    module: name,
    ...(declared?.docsPath ? { docsPath: declared.docsPath } : {}),
    ...(moduleOn ? { pageOnly: true } : {}),
  };
}

/** Pages run while a module is installed, or still being checked (no flicker). */
const pagesMayRun = (phase: UIModuleInstallPhase) =>
  phase === "installed" || phase === "checking";

const contributionKey = (pluginId: string, contributionId: string) =>
  `${pluginId}:${contributionId}`;

/**
 * Combines the plugin's and the contribution's activation. Off wins over
 * pending, pending wins over on. A missing hook counts as on.
 */
function combine(
  states: Record<string, PluginActivationState>,
  ...keys: Array<string | null>
): PluginActivationState {
  let pending = false;
  for (const key of keys) {
    if (key === null) continue;
    const state = states[key];
    if (state === false) return false;
    if (state === undefined) pending = true;
  }
  return pending ? undefined : true;
}

/** Whether the plugin's and the contribution's own hooks let the user see it. */
function permitted(
  states: Record<string, PluginActivationState>,
  plugin: PluginManifest,
  contribution: PluginContribution,
): PluginActivationState {
  return combine(
    states,
    plugin.useActivation ? plugin.id : null,
    contribution.useActivation ? contributionKey(plugin.id, contribution.id) : null,
  );
}

interface ActiveContribution<T> {
  plugin: PluginManifest;
  contribution: T;
  key: string;
  state: PluginActivationState;
}

/** Every contribution of the usable plugins with its combined activation state. */
function useContributions() {
  const { plugins, states, manifestPending, gatedPlugins } = useContext(PluginHostContext);
  return useMemo(() => {
    const result: ActiveContribution<PluginManifest["contributions"][number]>[] = [];
    for (const plugin of plugins) {
      // Until the server's modules list says which modules are on, plugins of
      // non-core modules are pending: their routes answer deep links, but
      // nothing of theirs is shown yet.
      const waiting = manifestPending && gatedPlugins.has(plugin.id);
      for (const contribution of plugin.contributions) {
        const key = contributionKey(plugin.id, contribution.id);
        const state = waiting
          ? undefined
          : combine(
              states,
              plugin.useActivation ? plugin.id : null,
              contribution.useActivation ? key : null,
            );
        result.push({ plugin, contribution, key, state });
      }
    }
    return result;
  }, [plugins, states, manifestPending, gatedPlugins]);
}

export interface PluginProviderProps {
  modules: UIModuleManifest[];
  /** Modules passed to CoreUI the legacy way; active plugin panels are added. */
  externalModules?: ExternalModule[];
  children: ReactNode;
}

const NO_MODULES: ExternalModule[] = [];

export function PluginProvider({
  modules,
  externalModules = NO_MODULES,
  children,
}: PluginProviderProps) {
  const catalog = useMemo(() => buildCatalog(modules), [modules]);

  const [serverModules, setServerModules] = useState<ServerModules>(undefined);
  const manifestPending = serverModules === undefined;
  const disabled = useMemo(
    () => manifestDisabled(catalog, serverModules),
    [catalog, serverModules],
  );
  const gatedPlugins = useMemo(() => {
    const ids = new Set<string>();
    for (const { module, plugins } of catalog) {
      if (!module.core) for (const plugin of plugins) ids.add(plugin.id);
    }
    return ids;
  }, [catalog]);

  const [installOverrides, setInstallOverrides] = useState<
    Record<string, UIModuleInstallPhase>
  >({});
  const setInstallPhase = useCallback(
    (moduleId: string, phase: UIModuleInstallPhase | undefined) => {
      setInstallOverrides((prev) => {
        const next = { ...prev };
        if (phase === undefined) delete next[moduleId];
        else next[moduleId] = phase;
        return next;
      });
    },
    [],
  );

  const [states, setStates] = useState<Record<string, PluginActivationState>>({});
  const report = useCallback((key: string, state: PluginActivationState) => {
    setStates((prev) =>
      key in prev && prev[key] === state ? prev : { ...prev, [key]: state },
    );
  }, []);

  // Install detection runs for every module, enabled or not, so the Module
  // manager can show what is installed.
  const installProbes = useMemo(() => {
    const list: ActivationProbeSpec[] = [];
    for (const { module } of catalog) {
      const useDetect = module.installation?.useDetect;
      if (module.core || !useDetect) continue;
      list.push({
        key: installKey(module.id),
        useActivation: () => {
          const detected = useDetect();
          return detected === undefined ? undefined : detected === "installed";
        },
      });
    }
    return list;
  }, [catalog]);

  const phases = useMemo(() => {
    const result: Record<string, UIModuleInstallPhase> = {};
    for (const { module } of catalog) {
      result[module.id] = installPhaseOf(module, states, installOverrides, manifestPending);
    }
    return result;
  }, [catalog, states, installOverrides, manifestPending]);

  // Install status for pages in other modules (useIsUIModuleInstalled), and of each
  // page by "<module>/<plugin>" (useIsUIPageInstalled): a module can be on with only some
  // of its pages listed. A module or page the server's modules list turns off counts as not
  // installed.
  const moduleStatus = useMemo<UIModuleStatusMap>(() => {
    const result: UIModuleStatusMap = {};
    for (const { module, plugins } of catalog) {
      const enabled = !!module.core || moduleEnabledByConfig(disabled, module.id);
      const phase = enabled ? phases[module.id] ?? "installed" : "not-installed";
      result[module.id] = phase;
      for (const plugin of plugins) {
        result[pluginKey(module.id, plugin.id)] =
          enabled && pluginEnabledByConfig(disabled, module.id, plugin.id) ? phase : "not-installed";
      }
    }
    return result;
  }, [catalog, phases, disabled]);

  // What the server's modules list turns off stays off for the page's lifetime; the
  // AI module manager cannot switch it back on.
  const [usable, offPlugins] = useMemo(() => {
    const on: PluginManifest[] = [];
    const off: OffPlugin[] = [];
    const unreadable = serverModules === CONFIG_UNREADABLE;
    // Modules the server serves pages of, by display name: what a plugin's `requires`
    // names. One of these is on, so a page it leaves out is not fixed by enabling it.
    const namesOn = new Set(
      catalog
        .filter(({ module }) => !!module.core || moduleEnabledByConfig(disabled, module.id))
        .map(({ module }) => module.name),
    );
    for (const { module, plugins } of catalog) {
      const installed = pagesMayRun(phases[module.id] ?? "installed");
      // Core modules cannot be turned off as a whole.
      const moduleListed = !!module.core || moduleEnabledByConfig(disabled, module.id);
      for (const plugin of plugins) {
        const listed = moduleListed && pluginEnabledByConfig(disabled, module.id, plugin.id);
        if (installed && listed) {
          on.push(plugin);
        } else if (!module.core && !unreadable) {
          // A core page that is turned off is simply gone: there is no module to turn on.
          off.push({
            plugin,
            requires: listed
              ? // The server serves the page; the module's backend is not installed.
                { type: "ui-module", module: module.id, name: module.name }
              : unlistedRequirement(plugin, module, moduleListed, namesOn),
          });
        }
      }
    }
    return [on, off];
  }, [catalog, phases, disabled, serverModules]);

  const probes = useMemo(() => {
    const list: ActivationProbeSpec[] = [...installProbes];
    for (const plugin of usable) {
      if (plugin.useActivation) {
        list.push({ key: plugin.id, useActivation: plugin.useActivation });
      }
      for (const contribution of plugin.contributions) {
        if (contribution.useActivation) {
          list.push({
            key: contributionKey(plugin.id, contribution.id),
            useActivation: contribution.useActivation,
          });
        }
      }
    }
    // A plugin that is off still answers who may see its menu items and pages (their
    // hooks are permission checks), so nobody is shown a locked item they could never open.
    for (const { plugin } of offPlugins) {
      if (plugin.useActivation) {
        list.push({ key: plugin.id, useActivation: plugin.useActivation });
      }
      for (const contribution of plugin.contributions) {
        const shown =
          contribution.type === "nav-item" ||
          contribution.type === "route" ||
          contribution.type === "page-tab";
        if (shown && contribution.useActivation) {
          list.push({
            key: contributionKey(plugin.id, contribution.id),
            useActivation: contribution.useActivation,
          });
        }
      }
    }
    return list;
  }, [usable, offPlugins, installProbes]);

  // Forget the answers of probes that no longer run (module uninstalled or
  // turned off), so a plugin that comes back starts as pending instead of
  // reusing an answer given on another page.
  useEffect(() => {
    const live = new Set(probes.map((probe) => probe.key));
    setStates((prev) => {
      const stale = Object.keys(prev).filter((key) => !live.has(key));
      if (!stale.length) return prev;
      const next = { ...prev };
      for (const key of stale) delete next[key];
      return next;
    });
  }, [probes]);

  const value = useMemo(
    () => ({
      catalog,
      plugins: usable,
      offPlugins,
      probes,
      states,
      report,
      phases,
      installOverrides,
      setInstallPhase,
      disabled,
      manifestPending,
      gatedPlugins,
      setServerModules,
    }),
    [
      catalog,
      usable,
      offPlugins,
      probes,
      states,
      report,
      phases,
      installOverrides,
      setInstallPhase,
      disabled,
      manifestPending,
      gatedPlugins,
    ],
  );

  return (
    <PluginHostContext.Provider value={value}>
      <UIModuleStatusProvider value={moduleStatus}>
        <PanelModules externalModules={externalModules}>
          <PageContributions>{children}</PageContributions>
        </PanelModules>
      </UIModuleStatusProvider>
    </PluginHostContext.Provider>
  );
}

/** Feeds active plugin panels into the existing mount-point system. */
function PanelModules({
  externalModules,
  children,
}: {
  externalModules: ExternalModule[];
  children: ReactNode;
}) {
  const contributions = useContributions();
  const modules = useMemo(() => {
    const panels: ExternalComponentModule[] = [];
    for (const { contribution, key, state } of contributions) {
      if (contribution.type === "panel" && state === true) {
        panels.push({
          kind: "component",
          mountPoint: contribution.mountPoint,
          moduleName: key,
          component: panelComponentFor(contribution),
          order: contribution.order,
          width: contribution.width,
        });
      }
    }
    // Stable sort: equal orders keep module registration order.
    panels.sort((a, b) => (a.order ?? 0) - (b.order ?? 0));
    return panels.length ? [...externalModules, ...panels] : externalModules;
  }, [contributions, externalModules]);
  return (
    <ExternalModuleProvider externalPageModules={modules}>
      {children}
    </ExternalModuleProvider>
  );
}

/**
 * Feeds page-level contributions to the pages that list them: agent types to
 * the "Add a New Agent" page (useAgentTypes), resource summaries to the
 * organization overview (useResourceSummaries).
 *
 * Agent types: one is listed once it is settled: its activation has
 * answered and its module's install detection is done. `isPending` says the
 * page's content may still change: a type or a panel at the page's mount point
 * is unsettled, so the page must not act on what it has yet (e.g. redirect).
 */
function PageContributions({ children }: { children: ReactNode }) {
  const contributions = useContributions();
  const { catalog, phases, offPlugins, states } = useContext(PluginHostContext);
  // Plugins of modules whose install detection is still running: they run
  // meanwhile (no flicker), but may turn out not installed.
  const checkingPlugins = useMemo(() => {
    const ids = new Set<string>();
    for (const { module, plugins } of catalog) {
      if (phases[module.id] !== "checking") continue;
      for (const plugin of plugins) ids.add(plugin.id);
    }
    return ids;
  }, [catalog, phases]);
  const value = useMemo(() => {
    const agentTypes: AgentTypeOption[] = [];
    let isPending = false;
    for (const { plugin, contribution, key, state } of contributions) {
      const isAgentType = contribution.type === "agent-type";
      const isPickerPanel =
        contribution.type === "panel" &&
        contribution.mountPoint === PLUGIN_MOUNT_POINTS.addNewAgentOptions;
      if (!isAgentType && !isPickerPanel) continue;
      if (state === undefined || checkingPlugins.has(plugin.id)) {
        isPending = true;
      } else if (isAgentType && state === true) {
        agentTypes.push({ ...contribution, key, pluginId: plugin.id });
      }
    }
    agentTypes.sort((a, b) => (a.order ?? 0) - (b.order ?? 0));
    return { agentTypes, isPending };
  }, [contributions, checkingPlugins]);
  // Resource cards on the organization overview: active ones only. A pending
  // card joins once settled; the overview reflows, so nothing waits for it.
  const resourceSummaries = useMemo(() => {
    const list: ResourceSummaryOption[] = [];
    for (const { plugin, contribution, key, state } of contributions) {
      if (contribution.type === "resource-summary" && state === true) {
        list.push({ ...contribution, key, pluginId: plugin.id });
      }
    }
    return list.sort((a, b) => (a.order ?? 0) - (b.order ?? 0));
  }, [contributions]);
  // Tabs added to other modules' pages: open ones, and those of plugins that are off, locked,
  // for the users their hooks would show them to.
  const pageTabs = useMemo(() => {
    const list: PageTabOption[] = [];
    const add = (
      plugin: PluginManifest,
      tab: PluginPageTabContribution,
      requires?: PluginNavRequirement,
    ) => {
      list.push({
        type: tab.type,
        id: tab.id,
        page: tab.page,
        label: tab.label,
        order: tab.order,
        key: contributionKey(plugin.id, tab.id),
        pluginId: plugin.id,
        ...(requires
          ? { requires }
          : {
              Component: panelComponentFor(tab) as ComponentType<Record<string, unknown>>,
            }),
      });
    };
    for (const { plugin, contribution, state } of contributions) {
      if (contribution.type === "page-tab" && state === true) add(plugin, contribution);
    }
    for (const { plugin, requires } of offPlugins) {
      for (const contribution of plugin.contributions) {
        if (contribution.type !== "page-tab") continue;
        if (permitted(states, plugin, contribution) === true) add(plugin, contribution, requires);
      }
    }
    return list.sort((a, b) => (a.order ?? 0) - (b.order ?? 0));
  }, [contributions, offPlugins, states]);
  return (
    <AgentTypesProvider value={value}>
      <ResourceSummariesProvider value={resourceSummaries}>
        <PageTabsProvider value={pageTabs}>{children}</PageTabsProvider>
      </ResourceSummariesProvider>
    </AgentTypesProvider>
  );
}

// ---------------------------------------------------------------------------
// Activation

function ActivationProbe({
  probeKey,
  useActivation,
  report,
}: {
  probeKey: string;
  useActivation: PluginActivationHook;
  report: PluginHostValue["report"];
}) {
  const state = useActivation();
  useEffect(() => {
    report(probeKey, state);
  }, [probeKey, state, report]);
  return null;
}

class ActivationBoundary extends Component<
  {
    probeKey: string;
    report: PluginHostValue["report"];
    /** Changes on navigation, so a hook that threw gets another try on the next page. */
    resetKey: string;
    children: ReactNode;
  },
  { failed: boolean }
> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidUpdate(prev: { resetKey: string }) {
    if (this.state.failed && prev.resetKey !== this.props.resetKey) {
      this.setState({ failed: false });
    }
  }

  componentDidCatch(error: unknown) {
    // A broken plugin must not take the console down with it.
    // eslint-disable-next-line no-console -- surface bad plugins to the operator
    console.error(
      `[plugins] Activation hook "${this.props.probeKey}" threw; treating it as inactive.`,
      error,
    );
    this.props.report(this.props.probeKey, false);
  }

  render() {
    return this.state.failed ? null : this.props.children;
  }
}

/**
 * Runs every plugin activation hook. Render it once inside the router and the
 * signed-in providers, at a route that matches all console pages, so hooks can
 * read the current org/project/agent params and call authenticated APIs.
 */
export function PluginActivators() {
  const { probes, report, setServerModules } = useContext(PluginHostContext);
  const { pathname } = useLocation();
  const config = useRuntimeConfig();
  useEffect(() => {
    if (config.data) {
      setServerModules(new Set(config.data.modules ?? []));
    } else if (config.isError) {
      warn("Could not read the modules that are on (/api/v1/config); showing the core pages only.");
      setServerModules(CONFIG_UNREADABLE);
    } else if (config.isPending) {
      setServerModules(undefined);
    }
  }, [config.data, config.isError, config.isPending, setServerModules]);
  return (
    <>
      {probes.map(({ key, useActivation }) => (
        // Keyed by id: a plugin keeps its probe (and hook state) across pages.
        <ActivationBoundary key={key} probeKey={key} report={report} resetKey={pathname}>
          <ActivationProbe
            probeKey={key}
            useActivation={useActivation}
            report={report}
          />
        </ActivationBoundary>
      ))}
    </>
  );
}

// ---------------------------------------------------------------------------
// Consumers

/**
 * Plugin pages for one level. Every enabled plugin's routes are returned,
 * including pending ones, so a deep link does not 404 while activation hooks
 * are still loading their data; render them with PluginRouteElement.
 */
/** Absolute route of each level, which absolute plugin paths must start with. */
const LEVEL_PATHS: Record<PluginLevel, string> = {
  org: absoluteRouteMap.children.org.path,
  project: absoluteRouteMap.children.org.children.projects.path,
  agent: absoluteRouteMap.children.org.children.projects.children.agents.path,
};

/**
 * Turns a plugin route path into one relative to its level. Relative paths
 * pass through; an absolute path (an absoluteRouteMap entry, optionally with
 * "/*") has the level's own path stripped. Returns null when an absolute path
 * is not under the level, which React Router would otherwise throw on,
 * taking the whole console down.
 */
function relativeToLevel(level: PluginLevel, path: string, key: string): string | null {
  if (!path.startsWith("/")) return path;
  const base = LEVEL_PATHS[level];
  if (path.startsWith(base + "/")) return path.slice(base.length + 1);
  warn(`Route "${key}" has path "${path}", which is not under its ${level} level (${base}); skipping it.`);
  return null;
}

/**
 * The routes of one level. A plugin that is off (see usePluginNavItemsForLevel) keeps its
 * URLs: each shows a page saying what to turn on, so a bookmark or shared link explains
 * itself instead of ending in "Page not found".
 */
export function usePluginRoutes(level: PluginLevel): ActivePluginRoute[] {
  const contributions = useContributions();
  const { offPlugins, states, manifestPending, gatedPlugins } = useContext(PluginHostContext);
  return useMemo(() => {
    const routes: ActivePluginRoute[] = [];
    const add = (
      plugin: PluginManifest,
      contribution: PluginRouteContribution,
      state: PluginActivationState,
      requires?: PluginNavRequirement,
    ) => {
      const key = contributionKey(plugin.id, contribution.id);
      const path =
        contribution.path === undefined
          ? undefined
          : relativeToLevel(level, contribution.path, key);
      if (path === null) return;
      routes.push({
        key,
        level,
        path,
        index: contribution.index,
        state,
        ...(requires ? { requires } : {}),
        Component: requires
          ? requiredPageFor(plugin, contribution, requires)
          : lazyFor(contribution.load),
      });
    };
    for (const { plugin, contribution, key, state } of contributions) {
      if (contribution.type !== "route" || contribution.level !== level) continue;
      if (state !== false) {
        add(plugin, contribution, state);
        continue;
      }
      // The plugin's own hook said no, and the plugin says what it requires.
      const waiting = manifestPending && gatedPlugins.has(plugin.id);
      if (
        waiting || contribution.index ||
        !plugin.requires || !plugin.useActivation || states[plugin.id] !== false
      ) {
        continue;
      }
      // Only for a user the route's own hook lets in (the plugin's is why it is off).
      const own = combine(states, contribution.useActivation ? key : null);
      if (own !== false) add(plugin, contribution, own, plugin.requires);
    }
    for (const { plugin, requires } of offPlugins) {
      for (const contribution of plugin.contributions) {
        // Not a level's landing page: that stays with whichever plugin runs it.
        if (contribution.type !== "route" || contribution.level !== level || contribution.index) {
          continue;
        }
        // Only for a user who could open the page were the plugin on.
        const state = permitted(states, plugin, contribution);
        if (state !== false) add(plugin, contribution, state, requires);
      }
    }
    return routes;
  }, [contributions, level, offPlugins, states, manifestPending, gatedPlugins]);
}

/**
 * Every active plugin nav item for one level, in any section, sorted by
 * `order`. Pending items are hidden until their activation settles.
 *
 * A plugin of a non-core module that does not run (module off on the server, module not installed)
 * still shows its items, locked and saying what to turn on, to the users its permission
 * hooks let see them. So does a running plugin with `requires` whose own activation hook
 * said no. Neither while it is still deciding.
 */
export function usePluginNavItemsForLevel(
  level: PluginNavItemContribution["level"],
): ActivePluginNavItem[] {
  const contributions = useContributions();
  const { offPlugins, states, manifestPending, gatedPlugins } = useContext(PluginHostContext);
  return useMemo(() => {
    const items: ActivePluginNavItem[] = [];
    const addLocked = (
      plugin: PluginManifest,
      requires: PluginNavRequirement,
      /** The plugin's own hook said no (that is why it locks): ask only the item's. */
      pluginSaidNo = false,
    ) => {
      for (const contribution of plugin.contributions) {
        if (contribution.type !== "nav-item" || contribution.level !== level) continue;
        const state = pluginSaidNo
          ? combine(
              states,
              contribution.useActivation ? contributionKey(plugin.id, contribution.id) : null,
            )
          : permitted(states, plugin, contribution);
        if (state === true) {
          items.push({
            ...contribution,
            key: contributionKey(plugin.id, contribution.id),
            pluginId: plugin.id,
            locked: true,
            requires,
          });
        }
      }
    };
    for (const { plugin, requires } of offPlugins) addLocked(plugin, requires);
    const deactivated = new Set<PluginManifest>();
    for (const { plugin, contribution, key, state } of contributions) {
      if (contribution.type === "nav-item" && state === true && contribution.level === level) {
        items.push({ ...contribution, key, pluginId: plugin.id });
      }
      const waiting = manifestPending && gatedPlugins.has(plugin.id);
      if (!waiting && plugin.requires && plugin.useActivation && states[plugin.id] === false) {
        deactivated.add(plugin);
      }
    }
    for (const plugin of deactivated) addLocked(plugin, plugin.requires!, true);
    return items.sort((a, b) => (a.order ?? 0) - (b.order ?? 0));
  }, [contributions, level, offPlugins, states, manifestPending, gatedPlugins]);
}

/**
 * Every active agent tab, in group order (AGENT_TAB_GROUPS) and then by `order`.
 * Pending tabs are hidden until their activation settles.
 */
export function usePluginAgentTabs(): ActivePluginAgentTab[] {
  const contributions = useContributions();
  return useMemo(() => {
    const tabs: ActivePluginAgentTab[] = [];
    for (const { plugin, contribution, key, state } of contributions) {
      if (contribution.type === "agent-tab" && state === true) {
        tabs.push({ ...contribution, key, pluginId: plugin.id });
      }
    }
    const rank = (tab: ActivePluginAgentTab) => AGENT_TAB_GROUPS.indexOf(tab.group ?? "main");
    return tabs.sort((a, b) => rank(a) - rank(b) || (a.order ?? 0) - (b.order ?? 0));
  }, [contributions]);
}

// ---------------------------------------------------------------------------
// Module manager

export interface UIModulePluginStatus {
  id: string;
  name: string;
  pages: number;
  navItems: number;
  agentTabs: number;
  panels: number;
}

export interface UIModuleStatus {
  id: string;
  name: string;
  description: string;
  /** Core modules are always installed and cannot be turned off as a whole. */
  core: boolean;
  /** False when the module's server module is off. */
  enabled: boolean;
  /** Where the module is in its install lifecycle. */
  installPhase: UIModuleInstallPhase;
  installation: UIModuleManifest["installation"];
  /** The module's own extra setup content, if any. */
  SetupContent: LazyExoticComponent<ComponentType> | null;
  plugins: UIModulePluginStatus[];
}

/**
 * Every module with its install state, plus a setter for the install phase
 * (kept in memory until the page reloads).
 */
export function useUIModuleManager() {
  const { catalog, phases, installOverrides, setInstallPhase, disabled } =
    useContext(PluginHostContext);

  const modules = useMemo<UIModuleStatus[]>(() => {
    return catalog.map(({ module, plugins }) => ({
      id: module.id,
      name: module.name,
      description: module.description,
      core: !!module.core,
      enabled: !!module.core || moduleEnabledByConfig(disabled, module.id),
      installPhase: phases[module.id] ?? "installed",
      installation: module.installation,
      SetupContent: module.setup ? lazyFor(module.setup) : null,
      plugins: plugins.map((plugin) => {
        // Stand-ins for pages that aren't built yet don't count.
        const count = (type: string) =>
          plugin.contributions.filter((c) => c.type === type && !c.placeholder).length;
        return {
          id: plugin.id,
          name: plugin.name,
          pages: count("route"),
          navItems: count("nav-item"),
          agentTabs: count("agent-tab"),
          panels: count("panel"),
        };
      }),
    }));
  }, [catalog, phases, disabled]);

  const resetChanges = useCallback(() => {
    for (const moduleId of Object.keys(installOverrides)) {
      setInstallPhase(moduleId, undefined);
    }
  }, [installOverrides, setInstallPhase]);

  return {
    modules,
    /** True when an install phase was changed here since load. */
    hasChanges: Object.keys(installOverrides).length > 0,
    /** Sets a module's install phase; undefined goes back to detection. */
    setInstallPhase,
    resetChanges,
  };
}
