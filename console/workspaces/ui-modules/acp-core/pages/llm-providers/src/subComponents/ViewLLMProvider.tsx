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
  ManagedBadge,
  useConfirmIfUnsaved,
} from "@agent-management-platform/shared-component";
import {
  useGetLLMProvider,
  useListLLMProviderTemplates,
  useUpdateLLMProvider,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  PLUGIN_PAGE_TABS,
  type LLMProviderTabProps,
  type UpdateLLMProviderRequest,
} from "@agent-management-platform/types";
import {
  CreatedMetadata,
  LockedPageTab,
  PageLayout,
  truncateName,
  usePageTabs,
} from "@agent-management-platform/views";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import {
  Box,
  Button,
  Card,
  Chip,
  Divider,
  Stack,
  Tab,
  Tabs,
} from "@wso2/oxygen-ui";
import { Edit, Lock } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { LLMProviderConnectionTab } from "./LLMProviderConnectionTab";
import { LLMProviderOverviewTab } from "./LLMProviderOverviewTab";
import { LLMProviderModelsUsingTab } from "./ModelUsage/LLMProviderModelsUsingTab";

// The page's own tabs; modules add theirs after these (PLUGIN_PAGE_TABS.llmProvider), e.g.
// the AI Gateway's Deployment and Security tabs, which show locked while the gateway is off.
// "Models" lists the Models that target the provider, for users who can read Models. The
// provider's own model catalog (LLMProviderModelsTab) is hidden until it is ready.
const OWN_TABS = [
  { id: "overview", label: "Overview" },
  { id: "connection", label: "Connection" },
  { id: "models", label: "Models" },
] as const;

export const ViewLLMProvider: React.FC = () => {
  const [tabId, setTabIdState] = useState<string>("overview");
  const confirmIfUnsaved = useConfirmIfUnsaved();
  // Inactive panels unmount, so switching tabs would drop unsaved edits.
  const setTabId = useCallback(
    (id: string) => {
      if (id === tabId) return;
      confirmIfUnsaved(() => setTabIdState(id));
    },
    [confirmIfUnsaved, tabId],
  );
  const moduleTabs = usePageTabs(PLUGIN_PAGE_TABS.llmProvider);
  const canReadModels = useFeatureAccess("model_read");
  const ownTabs = OWN_TABS.filter((tab) => tab.id !== "models" || canReadModels);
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
        // The PUT replaces the whole provider, so an endpoint a tab leaves out (the connection
        // tab sends only main) keeps its stored URL and redacted credential, not released.
        body: {
          ...providerData,
          ...fields,
          ...(fields.upstream && {
            upstream: { ...providerData?.upstream, ...fields.upstream },
          }),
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

  const tabProps: LLMProviderTabProps = {
    orgName: orgId ?? "",
    providerId: providerId ?? "",
    onSelectTab: setTabId,
  };
  const selectedModuleTab = moduleTabs.find((tab) => tab.id === tabId);
  const loadError =
    providerError instanceof Error
      ? providerError
      : providerError
        ? new Error(getErrorMessage(providerError))
        : null;

  const templateLogoUrl = template?.metadata?.logoUrl;
  const templateDisplayName = template?.name ?? providerData?.template ?? "";
  const openapiSpecUrl = template?.metadata?.openapiSpecUrl;
  const authValuePrefix = template?.metadata?.auth?.valuePrefix ?? "";

  const providerName = providerData?.name ?? providerId ?? "";
  const description = providerData?.description?.trim();

  return (
    <PageLayout
      title={truncateName(providerName)}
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
          {providerData?.managed && <ManagedBadge managed={providerData.managed} />}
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
        </Stack>
      }
      meta={<CreatedMetadata createdAt={providerData?.createdAt} />}
    >
      <Stack spacing={3}>
        {/* Tabbed content card */}
        <Card variant="outlined">
          <Tabs
            value={tabId}
            onChange={(_, v: string) => setTabId(v)}
            variant="scrollable"
            allowScrollButtonsMobile
          >
            {ownTabs.map((tab) => (
              <Tab key={tab.id} value={tab.id} label={tab.label} />
            ))}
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

          <Box role="tabpanel" sx={{ px: 3, pb: 3, pt: 2 }}>
            {tabId === "overview" && (
              <LLMProviderOverviewTab
                providerData={providerData}
                openapiSpecUrl={openapiSpecUrl}
                orgName={orgId}
                providerId={providerId}
                isLoading={isLoading}
                error={loadError}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
                onSelectTab={setTabId}
              />
            )}
            {tabId === "connection" && (
              <LLMProviderConnectionTab
                providerData={providerData}
                valuePrefix={authValuePrefix}
                isLoading={isLoading}
                onUpdate={updateProvider}
                isUpdating={isUpdating}
              />
            )}
            {tabId === "models" && canReadModels && (
              <LLMProviderModelsUsingTab providerData={providerData} orgName={orgId} />
            )}
            {selectedModuleTab &&
              (selectedModuleTab.Component ? (
                <selectedModuleTab.Component {...tabProps} />
              ) : (
                <LockedPageTab tab={selectedModuleTab} />
              ))}
          </Box>
        </Card>
      </Stack>
    </PageLayout>
  );
};

export default ViewLLMProvider;
