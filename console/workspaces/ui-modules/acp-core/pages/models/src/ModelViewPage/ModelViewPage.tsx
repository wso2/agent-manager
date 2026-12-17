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

import { useCallback, useState } from "react";
import { Box, Button, Card, Divider, Tab, Tabs } from "@wso2/oxygen-ui";
import { Edit, Lock } from "@wso2/oxygen-ui-icons-react";
import { Link, useLocation, useParams } from "react-router-dom";
import { useGetModel } from "@agent-management-platform/api-client";
import {
  editModelPath,
  ManagedBadge,
  modelsPath,
  ResourceLoadState,
  useConfirmIfUnsaved,
  useEndpoints,
  useModelsAccess,
} from "@agent-management-platform/shared-component";
import { PLUGIN_PAGE_TABS, type ModelTabProps } from "@agent-management-platform/types";
import {
  LockedPageTab,
  PageLayout,
  returnToState,
  truncateName,
  usePageTabs,
} from "@agent-management-platform/views";
import { ModelEndpointsTab } from "./subComponents/ModelEndpointsTab";
import { OverviewTab } from "./subComponents/OverviewTab";
import { RoutingTab } from "./subComponents/RoutingTab";

/**
 * A Model's page. Its own tabs are Overview, Routing and Model endpoints (when the organization
 * has more than one endpoint); modules add theirs after these (PLUGIN_PAGE_TABS.model), e.g. the
 * AI Gateway's Policies, Deployments and API keys, which show locked while the gateway is off.
 */
export function ModelViewPage() {
  const { orgId = "", modelId = "" } = useParams<{ orgId: string; modelId: string }>();
  const location = useLocation();
  const [tabId, setTabIdState] = useState("overview");
  const confirmIfUnsaved = useConfirmIfUnsaved();
  // Inactive panels unmount, so switching tabs would drop unsaved edits.
  const setTabId = useCallback(
    (id: string) => {
      if (id === tabId) return;
      confirmIfUnsaved(() => setTabIdState(id));
    },
    [confirmIfUnsaved, tabId],
  );
  const moduleTabs = usePageTabs(PLUGIN_PAGE_TABS.model);
  const { canWrite } = useModelsAccess();
  const { data: model, isLoading, error } = useGetModel({ orgName: orgId, modelId });
  const { endpoints } = useEndpoints(orgId);
  // Only the default endpoint: nothing to choose, so no tab.
  const hasEndpointChoice = endpoints.length > 1;

  if (isLoading || !model) {
    return (
      <ResourceLoadState
        title="Model"
        backHref={modelsPath(orgId)}
        backLabel="Back to Model catalog"
        isLoading={isLoading}
        error={error}
      />
    );
  }

  const { spec, metadata } = model;
  const ownTabs = [
    { id: "overview", label: "Overview" },
    { id: "routing", label: "Routing" },
    ...(hasEndpointChoice ? [{ id: "endpoints", label: "Model endpoints" }] : []),
  ];
  const tabProps: ModelTabProps = { orgName: orgId, modelId: metadata.name };
  const selectedModuleTab = moduleTabs.find((tab) => tab.id === tabId);
  // Each tab names the one panel, which is labelled by the selected tab.
  const tabIdOf = (id: string) => `model-tab-${id}`;
  const panelId = "model-tabpanel";

  return (
    <PageLayout
      title={truncateName(spec.displayName)}
      description={spec.description}
      backHref={modelsPath(orgId)}
      backLabel="Back to Model catalog"
      titleTail={
        model.status?.managed ? (
          <Box sx={{ ml: 1 }}>
            <ManagedBadge managed={model.status.managed} />
          </Box>
        ) : undefined
      }
      actions={
        // A Model a gateway manages opens the same page, with only its description editable.
        canWrite ? (
          <Button
            variant="contained"
            startIcon={<Edit size={16} />}
            component={Link}
            to={editModelPath(orgId, metadata.name)}
            state={returnToState(location)}
          >
            Edit model
          </Button>
        ) : undefined
      }
    >
      <Card variant="outlined">
        <Tabs
          value={tabId}
          onChange={(_, v: string) => setTabId(v)}
          variant="scrollable"
          allowScrollButtonsMobile
          aria-label="Model sections"
        >
          {ownTabs.map((tab) => (
            <Tab
              key={tab.id}
              value={tab.id}
              label={tab.label}
              id={tabIdOf(tab.id)}
              aria-controls={panelId}
            />
          ))}
          {moduleTabs.map((tab) => (
            <Tab
              key={tab.key}
              value={tab.id}
              label={tab.label}
              icon={tab.requires ? <Lock size={14} /> : undefined}
              iconPosition="end"
              id={tabIdOf(tab.id)}
              aria-controls={panelId}
            />
          ))}
        </Tabs>
        <Divider />
        <Box
          role="tabpanel"
          id={panelId}
          aria-labelledby={tabIdOf(tabId)}
          sx={{ p: { xs: 2, md: 3 } }}
        >
          {tabId === "overview" && <OverviewTab orgId={orgId} model={model} />}
          {tabId === "routing" && <RoutingTab orgId={orgId} model={model} />}
          {tabId === "endpoints" && <ModelEndpointsTab orgId={orgId} model={model} />}
          {selectedModuleTab &&
            (selectedModuleTab.Component ? (
              <selectedModuleTab.Component {...tabProps} />
            ) : (
              <LockedPageTab tab={selectedModuleTab} />
            ))}
        </Box>
      </Card>
    </PageLayout>
  );
}

export default ModelViewPage;
