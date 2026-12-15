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

import { createContext, useContext, useMemo, type ComponentType } from "react";
import { Button } from "@wso2/oxygen-ui";
import { ExternalLink, Lock } from "@wso2/oxygen-ui-icons-react";
import {
  globalConfig,
  type PluginNavRequirement,
  type PluginPageTabContribution,
} from "@agent-management-platform/types";
import { NoDataFound } from "../NoDataFound";
import {
  moduleDocsLabel,
  moduleRequiredText,
  moduleRequiredTitle,
} from "../ModuleRequiredDialog/messages";

/** A contributed page tab, as the shell's plugin host resolved it. */
export interface PageTabOption extends Omit<PluginPageTabContribution, "load"> {
  /** Unique across plugins: "<plugin>:<contribution>". */
  key: string;
  pluginId: string;
  /** The tab's content; it receives the page's props. Absent while the tab is locked. */
  Component?: ComponentType<Record<string, unknown>>;
  /** Set while the tab's plugin is off: the tab shows what to turn on instead. */
  requires?: PluginNavRequirement;
}

const PageTabsContext = createContext<PageTabOption[]>([]);

export const PageTabsProvider = PageTabsContext.Provider;

/**
 * The tabs other modules add to a page (a PLUGIN_PAGE_TABS value), sorted by `order`: open
 * ones, and locked ones whose module is off. Empty outside a plugin host (tests, stories).
 */
export function usePageTabs(page: string): PageTabOption[] {
  const tabs = useContext(PageTabsContext);
  return useMemo(() => tabs.filter((tab) => tab.page === page), [tabs, page]);
}

/** A locked tab's content: what it needs turned on. */
export function LockedPageTab({ tab }: { tab: PageTabOption }) {
  const requires = tab.requires;
  if (!requires) return null;
  const isConfig = requires.type === "config-module";
  const reason = isConfig
    ? requires.pageOnly
      ? "page-unavailable"
      : "not-enabled"
    : "not-installed";
  const module = isConfig ? requires.module : requires.name ?? requires.module;
  const docsLabel = moduleDocsLabel(reason, module);
  const docsHref =
    globalConfig?.docsUrl && docsLabel
      ? `${globalConfig.docsUrl.replace(/\/+$/, "")}${(isConfig && requires.docsPath) || "/"}`
      : undefined;
  return (
    <NoDataFound
      iconElement={Lock}
      disableBackground
      message={moduleRequiredTitle(reason, module, tab.label)}
      subtitle={moduleRequiredText(reason, module, tab.label)}
      action={
        docsHref && (
          <Button
            component="a"
            href={docsHref}
            target="_blank"
            rel="noopener noreferrer"
            variant="outlined"
            endIcon={<ExternalLink size={16} />}
          >
            {docsLabel}
          </Button>
        )
      }
    />
  );
}
