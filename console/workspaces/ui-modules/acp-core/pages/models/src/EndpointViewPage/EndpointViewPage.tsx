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
import { Alert, AlertTitle, Box, Card, Chip, Divider, Stack, Tab, Tabs } from "@wso2/oxygen-ui";
import { Lock } from "@wso2/oxygen-ui-icons-react";
import { useParams } from "react-router-dom";
import { useGetModelEndpoint, useListAllModels } from "@agent-management-platform/api-client";
import {
  clientFormat,
  endpointsPath,
  FactCard,
  FactGrid,
  isGatewayManaged,
  isReservedEndpoint,
  ManagedBadge,
  ManagedNotice,
  OverviewPanels,
  ResourceLoadState,
  useConfirmIfUnsaved,
} from "@agent-management-platform/shared-component";
import {
  PLUGIN_MOUNT_POINTS,
  PLUGIN_PAGE_TABS,
  type ModelEndpointTabProps,
} from "@agent-management-platform/types";
import {
  LockedPageTab,
  PageLayout,
  truncateName,
  usePageTabs,
} from "@agent-management-platform/views";
import { EndpointModelsCard } from "./subComponents/EndpointModelsCard";

/**
 * A model endpoint's page: its Overview, then the tabs modules add
 * (PLUGIN_PAGE_TABS.modelEndpoint),
 * e.g. the AI Gateway's Deployment, Transformers and API keys. The built-in openai endpoint, and
 * one a module manages, are read-only.
 */
export function EndpointViewPage() {
  const { orgId = "", endpointId = "" } = useParams<{ orgId: string; endpointId: string }>();
  const [tabId, setTabIdState] = useState("overview");
  const confirmIfUnsaved = useConfirmIfUnsaved();
  const setTabId = useCallback(
    (id: string) => {
      if (id === tabId) return;
      confirmIfUnsaved(() => setTabIdState(id));
    },
    [confirmIfUnsaved, tabId],
  );
  const moduleTabs = usePageTabs(PLUGIN_PAGE_TABS.modelEndpoint);
  const {
    data: endpoint,
    isLoading,
    error,
  } = useGetModelEndpoint({
    orgName: orgId,
    endpointId,
  });
  const modelsQuery = useListAllModels(
    { orgName: orgId },
    { endpoint: endpoint?.metadata.name },
    { enabled: Boolean(endpoint) },
  );

  if (isLoading || !endpoint) {
    return (
      <ResourceLoadState
        title="Endpoint"
        backHref={endpointsPath(orgId)}
        backLabel="Back to Model endpoints"
        isLoading={isLoading}
        error={error}
      />
    );
  }

  const { spec, metadata } = endpoint;
  const builtIn = isReservedEndpoint(endpoint);
  const managed = !builtIn && isGatewayManaged(endpoint);
  const format = clientFormat(spec.inboundFormat);
  const models = modelsQuery.data?.list ?? [];
  const tabProps: ModelEndpointTabProps = { orgName: orgId, endpointId: metadata.name };
  const selectedModuleTab = moduleTabs.find((tab) => tab.id === tabId);

  return (
    <PageLayout
      title={truncateName(spec.displayName)}
      description={spec.description}
      backHref={endpointsPath(orgId)}
      backLabel="Back to Model endpoints"
      titleTail={
        builtIn || endpoint.status?.managed ? (
          <Stack direction="row" spacing={1} alignItems="center" sx={{ ml: 1 }}>
            {builtIn && <Chip size="small" color="info" label="Default" />}
            <ManagedBadge managed={endpoint.status?.managed} />
          </Stack>
        ) : undefined
      }
    >
      <Card variant="outlined">
        <Tabs
          value={tabId}
          onChange={(_, v: string) => setTabId(v)}
          variant="scrollable"
          allowScrollButtonsMobile
          aria-label="Endpoint sections"
        >
          <Tab value="overview" label="Overview" />
          {moduleTabs.map((tab) => (
            <Tab
              key={tab.key}
              value={tab.id}
              label={tab.label}
              icon={tab.requires ? <Lock size={14} /> : undefined}
              iconPosition="end"
            />
          ))}
        </Tabs>
        <Divider />
        <Box role="tabpanel" sx={{ p: { xs: 2, md: 3 } }}>
          {tabId === "overview" && (
            <Stack spacing={3}>
              {builtIn && (
                <Alert severity="info">
                  <AlertTitle>Managed on the gateway</AlertTitle>
                  This endpoint is provisioned by the AI Gateway and cannot be edited or deleted
                  here. Changes made on the gateway are reflected in the Control Plane after
                  synchronization.
                </Alert>
              )}
              {managed && <ManagedNotice managed={endpoint.status?.managed} />}
              <FactGrid>
                <FactCard label="Path" value={spec.context} />
                <FactCard label="Client format" value={`${format.label} · ${format.paths[0]}`} />
                <FactCard
                  label="Models"
                  value={String(endpoint.status?.modelCount ?? models.length)}
                />
              </FactGrid>
              <OverviewPanels
                mountPoint={PLUGIN_MOUNT_POINTS.modelEndpointOverview}
                props={tabProps}
              />
              <EndpointModelsCard
                orgId={orgId}
                models={models}
                isLoading={modelsQuery.isLoading}
                isError={modelsQuery.isError}
              />
            </Stack>
          )}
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

export default EndpointViewPage;
