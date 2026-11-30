/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

import React, { useCallback, useMemo, useState } from "react";
import {
  getErrorMessage,
  useConfirmIfUnsaved,
} from "@agent-management-platform/shared-component";
import {
  useGetLLMProvider,
  useListLLMProviderTemplates,
  useUpdateLLMProvider,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  type UpdateLLMProviderRequest,
} from "@agent-management-platform/types";
import { CreatedMetadata, DiscoveredChip, PageLayout } from "@agent-management-platform/views";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  Alert,
  Box,
  Button,
  Card,
  Chip,
  Divider,
  Stack,
  Tab,
  Tabs,
} from "@wso2/oxygen-ui";
import { Edit } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { discoveredNotice } from "../utils/discoveredNotice";
import { LLMProviderAccessControlTab } from "./LLMProviderAccessControlTab";
import { LLMProviderAPIKeysTab } from "./LLMProviderAPIKeysTab";
import { LLMProviderConnectionTab } from "./LLMProviderConnectionTab";
import { LLMProviderConsumersTab } from "./LLMProviderConsumersTab";
import { LLMProviderDeploymentTab } from "./LLMProviderDeploymentTab";
import { LLMProviderGuardrailsTab } from "./LLMProviderGuardrailsTab";
// import { LLMProviderModelsTab } from "./LLMProviderModelsTab";
import { LLMProviderOverviewTab } from "./LLMProviderOverviewTab";
import { LLMProviderRateLimitingTab } from "./LLMProviderRateLimitingTab";
import { LLMProviderSecurityTab } from "./LLMProviderSecurityTab";

// Note: Model is hidden for now as it's not yet ready. 
// Will be added back once the implementation is complete and tested 

const TABS = [
  "Overview",
  "Connection",
  "Deployment",
  "Access Control",
  "Security",
  "API Keys",
  "Rate Limiting",
  "Guardrails",
  "Consumers",
  // "Models",
] as const;

type TabPanelProps = {
  value: number;
  index: number;
  children: React.ReactNode;
};

function TabPanel({ value, index, children }: TabPanelProps) {
  return (
    <Box role="tabpanel" hidden={value !== index} sx={{ pt: 2 }}>
      {value === index ? children : null}
    </Box>
  );
}

export const ViewLLMProvider: React.FC = () => {
  const [tabIndex, setTabIndexState] = useState(0);
  const confirmIfUnsaved = useConfirmIfUnsaved();
  // Inactive panels unmount, so switching tabs would drop unsaved edits.
  const setTabIndex = useCallback(
    (index: number) => {
      if (index === tabIndex) return;
      confirmIfUnsaved(() => setTabIndexState(index));
    },
    [confirmIfUnsaved, tabIndex],
  );
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("llm_provider");

  const { providerId, orgId } = useParams<{
    providerId: string;
    orgId: string;
  }>();

  const {
    data: providerData,
    isLoading,
    error: providerError,
  } = useGetLLMProvider({
    orgName: orgId,
    providerId,
  });

  const { mutateAsync: updateProviderMutation, isPending: isUpdating } =
    useUpdateLLMProvider();
  const updateProvider = useCallback(
    async (fields: UpdateLLMProviderRequest) => {
      return updateProviderMutation({
        params: { orgName: orgId, providerId },
        body: {
          ...providerData,
          ...fields,
        },
      });
    },
    [orgId, providerId, providerData, updateProviderMutation],
  );

  const { data: templatesData } = useListLLMProviderTemplates({
    orgName: orgId,
  });

  const template = useMemo(() => {
    const handle = providerData?.template;
    if (!handle || !templatesData?.templates) return null;
    return (
      templatesData.templates.find(
        (t) => t.name === handle || t.id === handle,
      ) ?? null
    );
  }, [providerData?.template, templatesData?.templates]);

  const templateLogoUrl = template?.metadata?.logoUrl;
  const templateDisplayName = template?.name ?? providerData?.template ?? "";
  const openapiSpecUrl = template?.metadata?.openapiSpecUrl;
  const authValuePrefix = template?.metadata?.auth?.valuePrefix ?? "";

  // A gateway owns a discovered provider's runtime; AMP keeps its own fields.
  const isDiscovered = providerData?.origin === "gateway";
  const gatewayName = providerData?.sourceGatewayName;
  const providerName = providerData?.name ?? providerId ?? "";
  const version = providerData?.version;
  const description = providerData?.description?.trim();

  return (
    <PageLayout
      title={providerName}
      description={description}
      backHref={generatePath(
        absoluteRouteMap.children.org.children.llmProviders.path,
        { orgId: orgId ?? "" },
      )}
      backLabel="Back to LLM providers"
      isLoading={isLoading}
      // The template's own logo identifies the provider better than a letter
      // tile; use a white background so dark logos (e.g. OpenAI's black mark)
      // remain visible in both light and dark themes.
      avatar={
        templateLogoUrl
          ? { src: templateLogoUrl, alt: templateDisplayName, color: "common.white" }
          : undefined
      }
      actions={
        providerData && canWrite ? (
          <Button
            variant="outlined"
            size="small"
            startIcon={<Edit size={16} />}
            onClick={() =>
              navigate(
                generatePath(
                  absoluteRouteMap.children.org.children.llmProviders.children.view
                    .children.edit.path,
                  { orgId: orgId ?? "", providerId: providerId ?? "" },
                ),
              )
            }
          >
            Edit LLM provider
          </Button>
        ) : undefined
      }
      titleTail={
        <Stack direction="row" spacing={1} alignItems="center" sx={{ ml: 1 }}>
          {isDiscovered && <DiscoveredChip gatewayName={gatewayName} />}
          {templateDisplayName && (
            <Chip
              label={templateDisplayName}
              icon={
                templateLogoUrl ? (
                  <Box
                    component="img"
                    src={templateLogoUrl}
                    alt={templateDisplayName}
                    sx={{
                      width: 14,
                      height: 14,
                      objectFit: "contain",
                      bgcolor: "common.white",
                      borderRadius: "2px",
                      p: "1px",
                      flexShrink: 0,
                    }}
                  />
                ) : undefined
              }
              size="small"
            />
          )}
          {version && <Chip label={version} size="small" variant="outlined" />}
        </Stack>
      }
      meta={<CreatedMetadata createdAt={providerData?.createdAt} />}
    >
      <Stack spacing={3}>
        {isDiscovered && (
          <Alert severity="info">
            {discoveredNotice(gatewayName)}
          </Alert>
        )}
        {/* Tabbed content card */}
        <Card variant="outlined">
          <Tabs
            value={tabIndex}
            onChange={(_, v: number) => setTabIndex(v)}
            variant="scrollable"
            allowScrollButtonsMobile
          >
            {TABS.map((label) => (
              <Tab key={label} label={label} />
            ))}
          </Tabs>
          <Divider />

          <Box sx={{ px: 3, pb: 3 }}>
            {/* Overview tab */}
            <TabPanel value={tabIndex} index={0}>
              <LLMProviderOverviewTab
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                orgName={orgId}
                providerId={providerId}
                isLoading={isLoading}
                error={providerError instanceof Error ? providerError
                  : providerError ? new Error(getErrorMessage(providerError)) : null}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                onGoToDeploymentTab={() =>
                  setTabIndex(TABS.indexOf("Deployment"))
                }
                readOnly={isDiscovered}
              />
            </TabPanel>

            {/* Connection tab */}
            <TabPanel value={tabIndex} index={1}>
              <LLMProviderConnectionTab
                readOnly={isDiscovered}
                providerData={providerData}
                valuePrefix={authValuePrefix}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
              />
            </TabPanel>

            {/* Deployment tab */}
            <TabPanel value={tabIndex} index={2}>
              <LLMProviderDeploymentTab
                readOnly={isDiscovered}
                providerData={providerData}
                orgName={orgId}
                providerId={providerId}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
              />
            </TabPanel>

            {/* Access Control tab */}
            <TabPanel value={tabIndex} index={3}>
              <LLMProviderAccessControlTab
                readOnly={isDiscovered}
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
              />
            </TabPanel>

            {/* Security tab */}
            <TabPanel value={tabIndex} index={4}>
              <LLMProviderSecurityTab
                readOnly={isDiscovered}
                providerData={providerData}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
              />
            </TabPanel>

            {/* API Keys tab */}
            <TabPanel value={tabIndex} index={5}>
              <LLMProviderAPIKeysTab
                providerData={providerData}
                orgName={orgId}
                providerId={providerId}
                isLoading={isLoading}
                error={providerError instanceof Error ? providerError
                  : providerError ? new Error(getErrorMessage(providerError)) : null}
                onGoToSecurityTab={() => setTabIndex(TABS.indexOf("Security"))}
              />
            </TabPanel>

            {/* Rate Limiting tab */}
            <TabPanel value={tabIndex} index={6}>
              <LLMProviderRateLimitingTab
                readOnly={isDiscovered}
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
              />
            </TabPanel>

            {/* Guardrails tab */}
            <TabPanel value={tabIndex} index={7}>
              <LLMProviderGuardrailsTab
                readOnly={isDiscovered}
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                isLoading={isLoading}
                error={providerError instanceof Error ? providerError :
                  providerError ? new Error(getErrorMessage(providerError)) : null}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
              />
            </TabPanel>

            {/* Consumers tab */}
            <TabPanel value={tabIndex} index={8}>
              <LLMProviderConsumersTab
                orgName={orgId}
                providerId={providerId}
              />
            </TabPanel>

            {/* Models tab */}
            {/* <TabPanel value={tabIndex} index={9}>
              <LLMProviderModelsTab
                providerData={providerData}
                isLoading={isLoading}
                error={providerError}
              />
            </TabPanel> */}
          </Box>
        </Card>
      </Stack>
    </PageLayout>
  );
};

export default ViewLLMProvider;
