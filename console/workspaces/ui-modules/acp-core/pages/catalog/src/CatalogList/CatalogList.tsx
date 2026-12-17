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

import { Box, Stack, Tab, Tabs } from "@wso2/oxygen-ui";
import { useParams, useSearchParams } from "react-router-dom";
import { LockedPageTab, PageLayout, usePageTabs } from "@agent-management-platform/views";
import { PLUGIN_PAGE_TABS, type CatalogAgentsTabProps } from "@agent-management-platform/types";
import { ManagedAgents } from "./subComponents/ManagedAgents";

const MANAGED_TAB = "managed";
const TAB_PARAM = "tab";

/**
 * The organization's Catalog: its agents across every project. The Managed tab is the core's
 * own; other modules add tabs after it (such as the unmanaged agents a discovery module finds),
 * and a tab whose module is off shows locked.
 */
export function CatalogList() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const moduleTabs = usePageTabs(PLUGIN_PAGE_TABS.catalogAgents);
  const [searchParams, setSearchParams] = useSearchParams();
  const tabs = [
    { key: MANAGED_TAB, label: "Managed" },
    ...moduleTabs.map((t) => ({ key: t.id, label: t.label })),
  ];
  const requested = searchParams.get(TAB_PARAM);
  const tab = tabs.find((t) => t.key === requested)?.key ?? MANAGED_TAB;
  const moduleTab = moduleTabs.find((t) => t.id === tab);
  const tabProps: CatalogAgentsTabProps = { orgName: orgId };
  // With Managed the only tab, the page shows no tabs, so "managed" would be explained nowhere.
  const showTabs = tabs.length > 1;

  return (
    <PageLayout
      title="Catalog"
      description="Agents available in your organization."
      disableIcon
    >
      <Stack spacing={3}>
        {/* One tab alone (Managed, when no module adds one) needs no tab bar. */}
        {showTabs && (
          <Box sx={{ borderBottom: 1, borderColor: "divider" }}>
            <Tabs
              value={tab}
              // A tab starts unfiltered: each tab's filters are its own.
              onChange={(_, v: string) => setSearchParams({ [TAB_PARAM]: v }, { replace: true })}
              aria-label="Agents"
            >
              {tabs.map((t) => (
                <Tab key={t.key} value={t.key} label={t.label} />
              ))}
            </Tabs>
          </Box>
        )}
        <Box>
          {tab === MANAGED_TAB ? (
            <ManagedAgents
              orgId={orgId}
              searchPlaceholder={showTabs ? "Search managed agents" : "Search agents"}
            />
          ) : (
            moduleTab &&
            (moduleTab.Component ? (
              <moduleTab.Component {...tabProps} />
            ) : (
              <LockedPageTab tab={moduleTab} />
            ))
          )}
        </Box>
      </Stack>
    </PageLayout>
  );
}
