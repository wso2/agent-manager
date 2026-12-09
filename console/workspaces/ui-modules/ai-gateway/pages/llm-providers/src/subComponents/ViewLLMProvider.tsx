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

import React, { useCallback, useMemo, useState } from "react";
import {
  getErrorMessage,
  useConfirmIfUnsaved,
} from "@agent-management-platform/shared-component";
import {
  modelErrorFromError,
  useGetLLMProvider,
  useListLLMProviderTemplates,
  useUpdateLLMProvider,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  type UpdateLLMProviderRequest,
} from "@agent-management-platform/types";
import { CreatedMetadata, PageLayout } from "@agent-management-platform/views";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  Alert,
  AlertTitle,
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
import { LLMProviderUsedByModelsTab } from "./ModelUsage/LLMProviderUsedByModelsTab";
import {
  ProviderUsedByModelsDialog,
  type ProviderUsedByModelsRefusal,
} from "./ModelUsage/ProviderUsedByModelsDialog";
import { useModelsPageAvailable } from "../hooks/useModelsPageAvailable";
import {
  isModelsOnly,
  PROVIDER_ROUTE_IN_USE,
  PROVIDER_USED_BY_MODELS,
  RESERVED_CONTEXT,
} from "../utils/modelUsage";

// Note: "Models offered" (the provider's model catalog, LLMProviderModelsTab) is hidden for
// now as it's not yet ready. "Models" lists the Models that target the provider.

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
  "Models",
  // "Models offered",
] as const;

type TabName = (typeof TABS)[number];

// A models-only provider has no route: these tabs configure only a route.
const ROUTE_ONLY_TABS: readonly TabName[] = [
  "Access Control",
  "Security",
  "API Keys",
  "Rate Limiting",
  "Guardrails",
  "Consumers",
];

type TabPanelProps = {
  value: TabName;
  name: TabName;
  children: React.ReactNode;
};

function TabPanel({ value, name, children }: TabPanelProps) {
  return (
    <Box role="tabpanel" hidden={value !== name} sx={{ pt: 2 }}>
      {value === name ? children : null}
    </Box>
  );
}

export const ViewLLMProvider: React.FC = () => {
  const [selectedTab, setSelectedTabState] = useState<TabName>("Overview");
  const confirmIfUnsaved = useConfirmIfUnsaved();
  const modelsAvailable = useModelsPageAvailable();
  const [refusal, setRefusal] = useState<ProviderUsedByModelsRefusal | null>(null);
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

  const modelsOnly = isModelsOnly(providerData?.exposure);
  const visibleTabs = useMemo(
    () =>
      TABS.filter((tab) => {
        if (tab === "Models") return modelsAvailable;
        if (!modelsOnly) return true;
        if (ROUTE_ONLY_TABS.includes(tab)) return false;
        // Saved, not deployed on its own: Deployment shows only to undo a placement it still has.
        if (tab === "Deployment") return (providerData?.gateways ?? []).length > 0;
        return true;
      }),
    [modelsAvailable, modelsOnly, providerData?.gateways],
  );
  const tab: TabName = visibleTabs.includes(selectedTab) ? selectedTab : "Overview";
  // Inactive panels unmount, so switching tabs would drop unsaved edits.
  const setTab = useCallback(
    (next: TabName) => {
      if (next === tab) return;
      confirmIfUnsaved(() => setSelectedTabState(next));
    },
    [confirmIfUnsaved, tab],
  );

  // The Model-feature refusals are explained in place, not as a snackbar.
  const { mutateAsync: updateProviderMutation, isPending: isUpdating } =
    useUpdateLLMProvider({
      quietCodes: [PROVIDER_USED_BY_MODELS, PROVIDER_ROUTE_IN_USE, RESERVED_CONTEXT],
    });
  const updateProvider = useCallback(
    async (fields: UpdateLLMProviderRequest) => {
      try {
        return await updateProviderMutation({
          params: { orgName: orgId, providerId },
          body: {
            ...providerData,
            ...fields,
          },
        });
      } catch (err) {
        const refused = modelErrorFromError(err);
        if (refused?.code === PROVIDER_USED_BY_MODELS && providerData) {
          setRefusal({
            action: "undeploy",
            providerHandle: providerData.id,
            providerName: providerData.name || providerData.id,
            message: refused.message,
          });
        }
        throw err;
      }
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
          {providerData && modelsOnly && (
            <Chip label="Models only" size="small" variant="outlined" color="info" />
          )}
          {providerData && !modelsOnly && modelsAvailable && providerData.context && (
            <Chip
              label={`Own route · ${providerData.context}`}
              size="small"
              variant="outlined"
            />
          )}
        </Stack>
      }
      meta={<CreatedMetadata createdAt={providerData?.createdAt} />}
    >
      <Stack spacing={3}>
        {modelsOnly && (
          <Alert severity="info">
            <AlertTitle>Models only</AlertTitle>
            This provider has no API route, so LLM proxies, agent configurations and API keys
            can&apos;t use it. Models call the vendor directly with its credential, and it goes
            to a gateway with each model that uses it.
          </Alert>
        )}
        {/* Tabbed content card */}
        <Card variant="outlined">
          <Tabs
            value={tab}
            onChange={(_, v: TabName) => setTab(v)}
            variant="scrollable"
            allowScrollButtonsMobile
          >
            {visibleTabs.map((label) => (
              <Tab key={label} label={label} value={label} />
            ))}
          </Tabs>
          <Divider />

          <Box sx={{ px: 3, pb: 3 }}>
            {/* Overview tab */}
            <TabPanel value={tab} name="Overview">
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
                onGoToDeploymentTab={() => setTab("Deployment")}
                readOnly={Boolean(providerData?.readOnly)}
              />
            </TabPanel>

            {/* Connection tab */}
            <TabPanel value={tab} name="Connection">
              <LLMProviderConnectionTab
                providerData={providerData}
                valuePrefix={authValuePrefix}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                readOnly={Boolean(providerData?.readOnly)}
              />
            </TabPanel>

            {/* Deployment tab */}
            <TabPanel value={tab} name="Deployment">
              <LLMProviderDeploymentTab
                providerData={providerData}
                orgName={orgId}
                providerId={providerId}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                readOnly={Boolean(providerData?.readOnly)}
              />
            </TabPanel>

            {/* Access Control tab */}
            <TabPanel value={tab} name="Access Control">
              <LLMProviderAccessControlTab
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                readOnly={Boolean(providerData?.readOnly)}
              />
            </TabPanel>

            {/* Security tab */}
            <TabPanel value={tab} name="Security">
              <LLMProviderSecurityTab
                providerData={providerData}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                readOnly={Boolean(providerData?.readOnly)}
              />
            </TabPanel>

            {/* API Keys tab */}
            <TabPanel value={tab} name="API Keys">
              <LLMProviderAPIKeysTab
                providerData={providerData}
                orgName={orgId}
                providerId={providerId}
                isLoading={isLoading}
                error={providerError instanceof Error ? providerError
                  : providerError ? new Error(getErrorMessage(providerError)) : null}
                onGoToSecurityTab={() => setTab("Security")}
              />
            </TabPanel>

            {/* Rate Limiting tab */}
            <TabPanel value={tab} name="Rate Limiting">
              <LLMProviderRateLimitingTab
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                readOnly={Boolean(providerData?.readOnly)}
              />
            </TabPanel>

            {/* Guardrails tab */}
            <TabPanel value={tab} name="Guardrails">
              <LLMProviderGuardrailsTab
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                isLoading={isLoading}
                error={providerError instanceof Error ? providerError :
                  providerError ? new Error(getErrorMessage(providerError)) : null}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                readOnly={Boolean(providerData?.readOnly)}
              />
            </TabPanel>

            {/* Consumers tab */}
            <TabPanel value={tab} name="Consumers">
              <LLMProviderConsumersTab
                orgName={orgId}
                providerId={providerId}
              />
            </TabPanel>

            {/* Models tab: the Models that target this provider */}
            <TabPanel value={tab} name="Models">
              <LLMProviderUsedByModelsTab
                providerData={providerData}
                orgName={orgId}
                onGoToAccessControl={
                  modelsOnly ? undefined : () => setTab("Access Control")
                }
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
      <ProviderUsedByModelsDialog
        orgName={orgId}
        refusal={refusal}
        onClose={() => setRefusal(null)}
      />
    </PageLayout>
  );
};

export default ViewLLMProvider;
