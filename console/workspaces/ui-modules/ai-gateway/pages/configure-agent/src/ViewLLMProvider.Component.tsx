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

import React, { useCallback, useId, useMemo, useState } from "react";
import { PageLayout } from "@agent-management-platform/views";
import {
  PolicyListSection,
  ResilienceTimeoutFields,
  useOrgEnvironmentsState,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  Alert,
  Box,
  Button,
  Chip,
  FormControl,
  MenuItem,
  Select,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { AlertTriangle, BookOpen } from "@wso2/oxygen-ui-icons-react";
import {
  generatePath,
  useLocation,
  useNavigate,
  useParams,
} from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  useGetAgent,
  useGetAgentModelConfig,
  useListAllCatalogLLMProviders,
  useListLLMProviderTemplates,
  useUpdateAgentModelConfig,
} from "@agent-management-platform/api-client";
import { RoutingSection } from "./Configure/subComponents/RoutingSection";
import { RoutingSummary } from "./Configure/subComponents/RoutingSummary";
import { LLMProxyAPIKeysSection } from "./Configure/subComponents/LLMProxyAPIKeysSection";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { CONFIGURE_TAB_PARAM } from "./configureTabs";
import { ConfigNameSection } from "./Configure/subComponents/ConfigNameSection";
import {
  buildConfigUpdateBody,
  validateResilienceByEnv,
} from "./ViewLLMProvider/llmConfigForm";
import { useLLMConfigDraft } from "./ViewLLMProvider/useLLMConfigDraft";
import { useLLMProviderOptions } from "./ViewLLMProvider/useLLMProviderOptions";
import { LLMIntegrationGuide } from "./ViewLLMProvider/LLMIntegrationGuide";
import { ProviderSelectDrawers } from "./ViewLLMProvider/ProviderSelectDrawers";
import { LLMProviderSection } from "./ViewLLMProvider/LLMProviderSection";

export const ViewLLMProviderComponent: React.FC = () => {
  const { orgId, projectId, agentId, configId } = useParams<{
    orgId: string;
    projectId: string;
    agentId: string;
    configId: string;
  }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { canWrite } = useResourceAccess("agent");

  type AuthInfoEntry = {
    type: string;
    in: string;
    name: string;
    value?: string;
  };
  const routeState = location.state as {
    authInfoByEnv?: Record<string, AuthInfoEntry>;
    openEnvPanel?: boolean;
  } | null;
  const authInfoByEnv = routeState?.authInfoByEnv;
  const environmentSelectId = useId();
  const environmentSelectLabelId = useId();

  const [selectedEnvIndex, setSelectedEnvIndex] = useState(0);
  const [snippetTab, setSnippetTab] = useState(0);
  // Open panel automatically on first visit after creation
  const [panelOpen, setPanelOpen] = useState(
    () => Boolean(routeState?.openEnvPanel || authInfoByEnv),
  );
  const [providerDrawerOpen, setProviderDrawerOpen] = useState(false);
  // The handle of the routed provider whose card's change drawer is open.
  const [routedDrawerFor, setRoutedDrawerFor] = useState<string | null>(null);
  // Whether the drawer to add a provider to the routing is open.
  const [addProviderOpen, setAddProviderOpen] = useState(false);

  const backHref =
    orgId && projectId && agentId
      ? `${generatePath(
        absoluteRouteMap.children.org.children.projects.children.agents
          .children.configure.path,
        { orgId, projectId, agentId },
      )}?${CONFIGURE_TAB_PARAM}=llm`
      : "#";

  const {
    data: config,
    isLoading: isLoadingConfig,
    isError: isConfigError,
  } = useGetAgentModelConfig({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
    configId,
  });

  const {
    environments,
    isLoading: isLoadingEnvironments,
    isError: isEnvironmentsError,
  } = useOrgEnvironmentsState(orgId);

  const isLoading = isLoadingConfig || isLoadingEnvironments;

  const { data: agent } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });

  const isExternal = agent?.provisioning?.type === "external";

  // Every page: the saved provider, and those a routing may name, can be anywhere in the catalog.
  const { data: catalogData } = useListAllCatalogLLMProviders({ orgName: orgId });

  const { data: templatesData } = useListLLMProviderTemplates({
    orgName: orgId,
  });

  const selectedEnvName = useMemo(
    () => environments[selectedEnvIndex]?.name ?? "",
    [environments, selectedEnvIndex],
  );

  const {
    guardrailsByEnv,
    resilienceByEnv,
    resilienceErrorsByEnv,
    setResilienceErrorsByEnv,
    envVarNames,
    setEnvVarNames,
    pendingProviderByEnv,
    setPendingProviderByEnv,
    routingByEnv,
    setRoutingByEnv,
    editedName,
    setEditedName,
    routingInvalid,
    isDirty,
    handleAddGuardrail,
    handleEditGuardrail,
    handleRemoveGuardrail,
    handleResilienceTimeoutChange,
    handleResilienceIdleTimeoutChange,
    handleResilienceTimeoutBlur,
    handleResilienceIdleTimeoutBlur,
    handleSelectProvider,
  } = useLLMConfigDraft(config, selectedEnvName);

  const envMapping = useMemo(
    () => config?.envMappings?.[selectedEnvName],
    [config, selectedEnvName],
  );

  const providerConfig = envMapping?.configuration;

  const {
    catalogProvider,
    selectedProviderUuid,
    effectiveRouting,
    routingPrimary,
    routingCandidates,
    routedSwapCandidates,
    addProviderCandidates,
    guardrailDisplayNames,
    templateMap,
    providers,
    orgGuardrails,
    templateLogo,
    templateDisplayName,
    guardrails,
  } = useLLMProviderOptions({
    orgId,
    catalogData,
    templatesData,
    environments,
    selectedEnvIndex,
    selectedEnvName,
    providerConfig,
    pendingProviderByEnv,
    routingByEnv,
    guardrailsByEnv,
    routedDrawerFor,
  });

  const updateConfig = useUpdateAgentModelConfig();
  // A save in flight resets the edits when it lands, so nothing edits the routing meanwhile.
  const saving = updateConfig.isPending;

  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handleSave = useCallback(() => {
    if (!orgId || !projectId || !agentId || !configId || !config) return;

    // Validate all environments' resilience fields before saving, not just the visible tab.
    const { errors: nextResilienceErrors, hasError: hasResilienceError } =
      validateResilienceByEnv(resilienceByEnv);
    if (hasResilienceError) {
      setResilienceErrorsByEnv(nextResilienceErrors);
      return;
    }
    // The routing section shows what is wrong.
    if (routingInvalid) return;

    // A name typed while this save is pending stays a draft.
    const submittedName = editedName;
    updateConfig.mutate(
      {
        params: {
          orgName: orgId,
          projName: projectId,
          agentName: agentId,
          configId,
        },
        body: buildConfigUpdateBody(
          config,
          environments,
          {
            guardrailsByEnv,
            resilienceByEnv,
            envVarNames,
            pendingProviderByEnv,
            routingByEnv,
            editedName,
          },
          providers,
        ),
      },
      {
        onSuccess: () => {
          setPendingProviderByEnv({});
          setRoutingByEnv({});
          setEditedName((current) => (current === submittedName ? null : current));
        },
      },
    );
  }, [
    orgId,
    projectId,
    agentId,
    configId,
    config,
    guardrailsByEnv,
    resilienceByEnv,
    envVarNames,
    pendingProviderByEnv,
    routingByEnv,
    routingInvalid,
    editedName,
    providers,
    environments,
    updateConfig,
    setResilienceErrorsByEnv,
    setPendingProviderByEnv,
    setRoutingByEnv,
    setEditedName,
  ]);

  if (isLoading) {
    return (
      <PageLayout
        title="Model configuration"
        backHref={backHref}
        disableIcon
        backLabel="Back to configure"
      >
        <Stack spacing={2}>
          <Skeleton variant="rounded" height={56} />
          <Skeleton variant="rounded" height={56} />
          <Skeleton variant="rounded" height={120} />
        </Stack>
      </PageLayout>
    );
  }

  if (isEnvironmentsError) {
    return (
      <PageLayout
        title="Model configuration"
        backHref={backHref}
        disableIcon
        backLabel="Back to configure"
      >
        <Alert severity="error" icon={<AlertTriangle size={18} />}>
          Failed to load the organization&apos;s environments. Please try again.
        </Alert>
      </PageLayout>
    );
  }

  if (isConfigError || !config) {
    return (
      <PageLayout
        title="Model configuration"
        backHref={backHref}
        disableIcon
        backLabel="Back to configure"
      >
        <Alert severity="error" icon={<AlertTriangle size={18} />}>
          Configuration not found or failed to load.
        </Alert>
      </PageLayout>
    );
  }

  const pageTitle =
    config.name || catalogProvider?.name || providerConfig?.providerName;

  const hasEmptyEnvVarName = (config.environmentVariables ?? []).some(
    (ev) => (envVarNames[ev.key] ?? ev.name).trim() === "",
  );
  const hasEmptyName = editedName !== null && editedName.trim() === "";

  const showPanel = (isExternal && !!providerConfig)
    || (!isExternal && (config.environmentVariables?.length ?? 0) > 0);

  return (
    <PageLayout
      title={pageTitle}
      backHref={backHref}
      disableIcon
      backLabel="Back to configuration listing"
      actions={
        showPanel ? (
          <Button
            variant="outlined"
            size="small"
            startIcon={<BookOpen size={16} />}
            onClick={() => setPanelOpen(true)}
          >
            {isExternal ? "Connect to LLM Provider" : "Environment Variables & Integration Guide"}
          </Button>
        ) : undefined
      }
    >
      <Stack spacing={3}>
        {updateConfig.isError && (
          <Alert
            severity="error"
            icon={<AlertTriangle size={18} />}
            onClose={() => updateConfig.reset()}
          >
            {updateConfig.error instanceof Error
              ? updateConfig.error.message
              : "Failed to update configuration. Please try again."}
          </Alert>
        )}

        <Stack spacing={3}>

          {canWrite && (
            <ConfigNameSection
              value={editedName ?? config.name}
              onChange={setEditedName}
              editable={editedName !== null}
              onEdit={() => setEditedName(config.name)}
            />
          )}

          {environments.length > 1 && (
            <Stack direction="row" spacing={2} alignItems="center" justifyContent="flex-end">
              <Typography
                id={environmentSelectLabelId}
                variant="body2"
                color="text.secondary"
              >
                Environment
              </Typography>
              <FormControl size="small" sx={{ minWidth: 260 }}>
                <Select
                  id={environmentSelectId}
                  labelId={environmentSelectLabelId}
                  value={selectedEnvIndex}
                  onChange={(event) => setSelectedEnvIndex(Number(event.target.value))}
                >
                  {environments.map((env, idx) => (
                    <MenuItem key={env.name} value={idx}>
                      {env.displayName ?? env.name}
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            </Stack>
          )}


          <ProviderSelectDrawers
            canWrite={canWrite}
            saving={saving}
            selectedEnvName={selectedEnvName}
            catalogData={catalogData}
            templateMap={templateMap}
            providerConfig={providerConfig}
            catalogProvider={catalogProvider}
            pendingProviderByEnv={pendingProviderByEnv}
            providers={providers}
            providerDrawerOpen={providerDrawerOpen}
            setProviderDrawerOpen={setProviderDrawerOpen}
            handleSelectProvider={handleSelectProvider}
            effectiveRouting={effectiveRouting}
            setRoutingByEnv={setRoutingByEnv}
            routingPrimary={routingPrimary}
            routedDrawerFor={routedDrawerFor}
            setRoutedDrawerFor={setRoutedDrawerFor}
            routedSwapCandidates={routedSwapCandidates}
            addProviderOpen={addProviderOpen}
            setAddProviderOpen={setAddProviderOpen}
            addProviderCandidates={addProviderCandidates}
          />

          <LLMProviderSection
            orgId={orgId}
            canWrite={canWrite}
            saving={saving}
            selectedEnvName={selectedEnvName}
            catalogData={catalogData}
            templateMap={templateMap}
            providerConfig={providerConfig}
            catalogProvider={catalogProvider}
            templateDisplayName={templateDisplayName}
            templateLogo={templateLogo}
            pendingProviderByEnv={pendingProviderByEnv}
            providers={providers}
            guardrailDisplayNames={guardrailDisplayNames}
            effectiveRouting={effectiveRouting}
            setRoutingByEnv={setRoutingByEnv}
            routingPrimary={routingPrimary}
            addProviderCandidates={addProviderCandidates}
            setProviderDrawerOpen={setProviderDrawerOpen}
            setRoutedDrawerFor={setRoutedDrawerFor}
            setAddProviderOpen={setAddProviderOpen}
          />

          {canWrite && routingPrimary ? (
            <RoutingSection
              orgId={orgId}
              primary={routingPrimary}
              candidates={routingCandidates}
              templateNames={(template) => templateMap.get(template ?? "")?.displayName}
              value={effectiveRouting}
              onChange={(next) =>
                setRoutingByEnv((prev) => ({ ...prev, [selectedEnvName]: next }))
              }
              disabled={updateConfig.isPending}
            />
          ) : (
            effectiveRouting && (
              <RoutingSummary
                routing={effectiveRouting}
                providerName={(handle) =>
                  catalogData?.entries?.find((e) => e.handle === handle)?.name
                }
              />
            )
          )}

          <PolicyListSection
            providerId={selectedProviderUuid}
            title="Guardrails"
            description="Add safety policies to enforce consistent protections."
            addButtonLabel="Add guardrail"
            drawerAddTitle="Add Guardrail"
            drawerEditTitle="Edit Guardrail"
            drawerAddSubtitle="Choose a guardrail to configure advanced options."
            drawerEditSubtitle="Update the guardrail configuration."
            policyNoun="guardrail"
            loadingLabel="Loading guardrails..."
            searchPlaceholder="Search guardrails"
            catalogErrorLabel="Failed to load guardrails."
            emptySearchTitle="No guardrails match your search"
            emptyCatalogTitle="No guardrails available"
            emptyCatalogDescription="No guardrail policies are available in the catalog."
            policies={guardrails}
            onAdd={handleAddGuardrail}
            onEdit={handleEditGuardrail}
            onRemove={handleRemoveGuardrail}
            readOnly={!canWrite}
          />

          <Box>
            <Typography variant="subtitle2" sx={{ mb: 0.5 }}>
              Provider Guardrails
            </Typography>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>
              Configured on the LLM provider itself, applied in addition to the guardrails above.
            </Typography>
            {orgGuardrails.length > 0 ? (
              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                {orgGuardrails.map((g) => (
                  <Chip key={g.key} label={g.label} variant="outlined" />
                ))}
              </Stack>
            ) : (
              <Typography variant="body2" color="text.secondary">
                No org-level guardrails configured.
              </Typography>
            )}
          </Box>

          {canWrite && (
          <Stack spacing={1}>
            <ResilienceTimeoutFields
              requestTimeout={resilienceByEnv[selectedEnvName]?.timeout ?? ""}
              onRequestTimeoutChange={handleResilienceTimeoutChange}
              onRequestTimeoutBlur={handleResilienceTimeoutBlur}
              requestTimeoutError={resilienceErrorsByEnv[selectedEnvName]?.timeout}
              idleTimeout={resilienceByEnv[selectedEnvName]?.idleTimeout ?? ""}
              onIdleTimeoutChange={handleResilienceIdleTimeoutChange}
              onIdleTimeoutBlur={handleResilienceIdleTimeoutBlur}
              idleTimeoutError={resilienceErrorsByEnv[selectedEnvName]?.idleTimeout}
            />
          </Stack>
          )}

          {canWrite && isDirty && (
            <Stack direction="row" spacing={1}>
              <Button
                variant="outlined"
                size="small"
                onClick={() => {
                  setPendingProviderByEnv({});
                  setRoutingByEnv({});
                  setEditedName(null);
                  allowNavigation(() => navigate(backHref));
                }}
              >
                Cancel
              </Button>
              <Button
                variant="contained"
                size="small"
                onClick={handleSave}
                disabled={
                  updateConfig.isPending || hasEmptyEnvVarName || hasEmptyName || routingInvalid
                }
              >
                {updateConfig.isPending ? "Saving…" : "Save"}
              </Button>
            </Stack>
          )}

        </Stack>

        {isExternal && providerConfig && (
          <LLMProxyAPIKeysSection
            orgName={orgId}
            projName={projectId}
            agentName={agentId}
            configId={configId}
            envName={selectedEnvName}
          />
        )}

      </Stack>

      <LLMIntegrationGuide
        showPanel={showPanel}
        isExternal={isExternal}
        config={config}
        providerConfig={providerConfig}
        catalogProvider={catalogProvider}
        templateDisplayName={templateDisplayName}
        authInfoByEnv={authInfoByEnv}
        selectedEnvName={selectedEnvName}
        envVarNames={envVarNames}
        setEnvVarNames={setEnvVarNames}
        snippetTab={snippetTab}
        setSnippetTab={setSnippetTab}
        panelOpen={panelOpen}
        setPanelOpen={setPanelOpen}
        canWrite={canWrite}
        onLeave={() => allowNavigation(() => navigate(backHref))}
        handleSave={handleSave}
        isDirty={isDirty}
        updateConfig={updateConfig}
        hasInvalidNames={hasEmptyEnvVarName || hasEmptyName || routingInvalid}
      />
    </PageLayout>
  );
};

export default ViewLLMProviderComponent;
