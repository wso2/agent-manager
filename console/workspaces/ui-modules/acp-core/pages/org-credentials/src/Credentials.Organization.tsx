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

import React, { useState } from "react";
import { Box, ListingTable, Stack, Tab, Tabs } from "@wso2/oxygen-ui";
import {
  generatePath,
  Navigate,
  Route,
  Routes,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { useCredentialsFeatures } from "@agent-management-platform/feature-management";
import {
  LockedPageTab,
  PageLayout,
  TabActionsProvider,
  usePageTabs,
} from "@agent-management-platform/views";
import {
  absoluteRouteMap,
  PLUGIN_PAGE_TABS,
  relativeRouteMap,
  type CredentialsTabProps,
} from "@agent-management-platform/types";
import { OAuth2KeyEditor } from "./subComponents/OAuth2KeyEditor";
import { OAuth2KeysTab } from "./subComponents/OAuth2KeysTab";

const OAUTH2_KEYS_TAB = "oauth2-keys";

const oauth2KeyRoutes = relativeRouteMap.children.org.children.credentials.children.oauth2Keys;

function CredentialsPage() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { canViewOAuth2Keys } = useCredentialsFeatures();
  // Other modules' tabs follow the page's own, such as the AI Gateway's API Keys; one whose module
  // is off shows locked.
  const moduleTabs = usePageTabs(PLUGIN_PAGE_TABS.credentials);
  const [searchParams, setSearchParams] = useSearchParams();
  const tabs = [
    ...(canViewOAuth2Keys ? [{ key: OAUTH2_KEYS_TAB, label: "OAuth2 Clients" }] : []),
    ...moduleTabs.map((t) => ({ key: t.id, label: t.label })),
  ];
  const requested = searchParams.get("tab");
  const tab = tabs.find((t) => t.key === requested)?.key ?? tabs[0]?.key;
  const moduleTab = moduleTabs.find((t) => t.id === tab);
  const tabProps: CredentialsTabProps = { orgName: orgId };
  // Next to the tabs: where the active tab's create button goes (UX guidelines, tabbed card).
  const [tabActions, setTabActions] = useState<HTMLElement | null>(null);

  return (
    <PageLayout
      title="Credentials"
      description="The keys your applications and agents authenticate with."
      disableIcon
    >
      {/* One box around the tabs and their lists, as on the Events page. */}
      <ListingTable.Container>
        <Stack spacing={2.5}>
          <Box
            sx={{
              display: "flex",
              alignItems: "center",
              gap: 2,
              pr: 2,
              borderBottom: 1,
              borderColor: "divider",
            }}
          >
            <Tabs
              value={tab ?? false}
              onChange={(_, v: string) => setSearchParams({ tab: v }, { replace: true })}
              sx={{ flex: 1, minWidth: 0 }}
            >
              {tabs.map((t) => (
                <Tab key={t.key} value={t.key} label={t.label} />
              ))}
            </Tabs>
            <Box ref={setTabActions} sx={{ display: "flex", gap: 1, py: 1 }} />
          </Box>
          <TabActionsProvider slot={tabActions}>
            <Box sx={{ px: 2, pb: 2 }}>
              {tab === OAUTH2_KEYS_TAB ? (
                <OAuth2KeysTab />
              ) : (
                moduleTab &&
                (moduleTab.Component ? (
                  <moduleTab.Component {...tabProps} />
                ) : (
                  <LockedPageTab tab={moduleTab} />
                ))
              )}
            </Box>
          </TabActionsProvider>
        </Stack>
      </ListingTable.Container>
    </PageLayout>
  );
}

export const CredentialsOrganization: React.FC = () => {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { canCreateOAuth2Keys, canUpdateOAuth2Keys } = useCredentialsFeatures();
  const keyRoute = (child: { path: string }) => `${oauth2KeyRoutes.path}/${child.path}`;

  return (
    <Routes>
      <Route index element={<CredentialsPage />} />
      {canCreateOAuth2Keys && (
        <>
          <Route
            path={keyRoute(oauth2KeyRoutes.children.add)}
            element={<OAuth2KeyEditor mode="register" />}
          />
          <Route
            path={keyRoute(oauth2KeyRoutes.children.import)}
            element={<OAuth2KeyEditor mode="import" />}
          />
        </>
      )}
      {canUpdateOAuth2Keys && (
        <Route
          path={keyRoute(oauth2KeyRoutes.children.edit)}
          element={<OAuth2KeyEditor mode="edit" />}
        />
      )}
      <Route
        path="*"
        element={
          <Navigate
            replace
            to={generatePath(absoluteRouteMap.children.org.children.credentials.path, { orgId })}
          />
        }
      />
    </Routes>
  );
};

export default CredentialsOrganization;
