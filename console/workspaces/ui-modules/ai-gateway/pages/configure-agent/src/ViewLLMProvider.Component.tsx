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
  Card,
  CardContent,
  Chip,
  FormControl,
  IconButton,
  MenuItem,
  Select,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  AlertTriangle,
  BookOpen,
  Edit,
  ExternalLink,
  Plus,
  Trash,
} from "@wso2/oxygen-ui-icons-react";
import {
  Link as RouterLink,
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
import { ProviderDisplay } from "./Configure/subComponents/ProviderDisplay";
import { ProviderSelectDrawer } from "./ProviderSelectDrawer";
import { EmptyConfigCard } from "./Configure/subComponents/EmptyConfigCard";
import { RoutingSection } from "./Configure/subComponents/RoutingSection";
import { RoutingSummary } from "./Configure/subComponents/RoutingSummary";
import {
  addRoutingProvider,
  canBeRoutingPrimary,
  removeRoutingProvider,
  routedModelsByProvider,
  swapRoutingProviders,
} from "./utils/routing";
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


          {canWrite && (
          <ProviderSelectDrawer
            open={providerDrawerOpen}
            onClose={() => setProviderDrawerOpen(false)}
            providers={providers}
            templateMap={templateMap}
            selectedUuid={
              pendingProviderByEnv[selectedEnvName] ??
              (catalogProvider ? catalogData?.entries?.find(
                (e) => e.handle === providerConfig?.providerName,
              )?.uuid : undefined)
            }
            subtitle="Choose the catalog provider for this agent."
            onSelect={handleSelectProvider}
          />
          )}

          {canWrite && effectiveRouting && (
            <ProviderSelectDrawer
              open={routedDrawerFor !== null}
              onClose={() => setRoutedDrawerFor(null)}
              providers={routedSwapCandidates}
              templateMap={templateMap}
              selectedUuid={
                routedDrawerFor
                  ? catalogData?.entries?.find((e) => e.handle === routedDrawerFor)?.uuid
                  : undefined
              }
              subtitle={
                "Choose the provider this routing sends these requests to. A provider of "
                + "another type serves other models: choose them again in the routing below."
              }
              onSelect={(uuid) => {
                const current = routedDrawerFor;
                const next = catalogData?.entries?.find((e) => e.uuid === uuid)?.handle;
                if (saving || !selectedEnvName || !current || !next || !effectiveRouting) return;
                if (next !== current) {
                  // Another template serves other models: leave them to choose again.
                  const templateOf = (handle: string) =>
                    catalogData?.entries?.find((e) => e.handle === handle)?.template;
                  setRoutingByEnv((prev) => ({
                    ...prev,
                    [selectedEnvName]: swapRoutingProviders(
                      effectiveRouting,
                      { [current]: next },
                      templateOf(next) !== templateOf(current),
                    ),
                  }));
                }
                setRoutedDrawerFor(null);
              }}
            />
          )}

          {canWrite && routingPrimary && (
            <ProviderSelectDrawer
              open={addProviderOpen}
              onClose={() => setAddProviderOpen(false)}
              providers={addProviderCandidates}
              templateMap={templateMap}
              selectedUuid={undefined}
              subtitle={
                "Choose a provider to route requests to as well, then choose its model in the "
                + "routing below."
              }
              onSelect={(uuid) => {
                const next = catalogData?.entries?.find((e) => e.uuid === uuid)?.handle;
                if (saving || !selectedEnvName || !next) return;
                setRoutingByEnv((prev) => ({
                  ...prev,
                  [selectedEnvName]: addRoutingProvider(
                    effectiveRouting,
                    routingPrimary.handle,
                    next,
                  ),
                }));
                setAddProviderOpen(false);
              }}
            />
          )}

          <Box>
          <Typography variant="subtitle1" sx={{ mb: 1 }}>
            {providerConfig?.routing ? "LLM Service Providers" : "LLM Service Provider"}
          </Typography>
          {(() => {
            const pendingUuid = pendingProviderByEnv[selectedEnvName];

            // No provider configured for this environment and none picked yet
            // — offer to add one instead of hiding the section entirely.
            if (!providerConfig && !pendingUuid) {
              if (!canWrite) {
                return (
                  <Typography variant="body2" color="text.secondary">
                    No provider is configured for this environment yet.
                  </Typography>
                );
              }
              return (
                <EmptyConfigCard
                  message="No provider is configured for this environment yet."
                  actionLabel="Select provider"
                  actionIcon={<Plus size={16} />}
                  onAction={() => setProviderDrawerOpen(true)}
                />
              );
            }

            const displayProvider = pendingUuid
              ? providers.find((p) => p.uuid === pendingUuid)
              : null;
            const displayCatalog = displayProvider
              ? catalogData?.entries?.find((e) => e.uuid === pendingUuid)
              : catalogProvider;
            const displayTemplate = displayCatalog?.template
              ? templateMap.get(displayCatalog.template)
              : (catalogProvider?.template
                ? {
                  displayName: templateDisplayName ?? catalogProvider.template,
                  logoUrl: templateLogo,
                }
                : null);

            const viewProviderHref = (handle: string | undefined) =>
              orgId && handle
                ? generatePath(
                  absoluteRouteMap.children.org.children.llmProviders.children.view.path,
                  { orgId, providerId: handle },
                )
                : undefined;
            const providerHref = viewProviderHref(displayCatalog?.handle);

            const routedModels = effectiveRouting
              ? routedModelsByProvider(effectiveRouting)
              : undefined;
            const routedCaption = (handle: string | undefined) => {
              if (!routedModels) return null;
              const models = handle ? routedModels.get(handle) : undefined;
              return (
                <Typography variant="body2" color="text.secondary" sx={{ mt: 1.5 }}>
                  {models?.length
                    ? `Routes ${models
                      .map((m) => `${m.model.trim() || "a model to choose"} (${m.share}%)`)
                      .join(", ")}`
                    : "Receives no requests while routing is on."}
                </Typography>
              );
            };

            const primaryCard = (
              <Card variant="outlined">
                <CardContent sx={{ position: "relative" }}>
                  <Stack
                    direction="row"
                    spacing={0.5}
                    sx={{ position: "absolute", top: 8, right: 8 }}
                  >
                    {canWrite && (
                      <Tooltip title="Change provider" placement="top" arrow>
                        <span>
                          <IconButton
                            size="small"
                            color="primary"
                            disabled={saving}
                            onClick={() => setProviderDrawerOpen(true)}
                            aria-label="Change provider"
                          >
                            <Edit size={16} />
                          </IconButton>
                        </span>
                      </Tooltip>
                    )}
                    {providerHref && (
                      <Tooltip title="View LLM provider" placement="top" arrow>
                        <IconButton
                          size="small"
                          color="primary"
                          component={RouterLink}
                          to={providerHref}
                          aria-label={`View LLM provider ${displayCatalog?.name ?? ""} in the organization`}
                        >
                          <ExternalLink size={16} />
                        </IconButton>
                      </Tooltip>
                    )}
                  </Stack>
                  <ProviderDisplay
                    provider={
                      displayCatalog
                        ? {
                          name: displayCatalog.name ?? providerConfig?.providerName ?? "",
                          template: displayCatalog.template,
                          version: displayCatalog.version,
                          deployments: displayCatalog.deployments,
                          security: displayCatalog.security,
                          rateLimiting: displayCatalog.rateLimiting,
                          policies: displayCatalog.policies?.map(
                            (name) => guardrailDisplayNames.get(name) ?? name,
                          ),
                        }
                        : { name: providerConfig?.providerName ?? "" }
                    }
                    isSelected={false}
                    hideCheckbox
                    templateInfo={displayTemplate ?? null}
                  />
                  {routedCaption(displayCatalog?.handle ?? providerConfig?.providerName)}
                </CardContent>
              </Card>
            );

            // Each other provider the routing sends requests to gets a card of its own.
            const primaryHandle = displayCatalog?.handle ?? providerConfig?.providerName;
            const routedHandles = [...(routedModels?.keys() ?? [])].filter(
              (handle) => handle !== primaryHandle,
            );
            // Routing needs an OpenAI-compatible main provider: offer to add one only then.
            const addProviderButton = canWrite
              && routingPrimary
              && canBeRoutingPrimary(routingPrimary.template) ? (
                <Box>
                  <Button
                    variant="outlined"
                    size="small"
                    startIcon={<Plus size={16} />}
                    onClick={() => setAddProviderOpen(true)}
                    disabled={saving || addProviderCandidates.length === 0}
                  >
                    Add provider
                  </Button>
                  {addProviderCandidates.length === 0 && (
                    <Typography variant="caption" color="text.secondary" sx={{ ml: 1.5 }}>
                      Every provider deployed in this environment is already in use.
                    </Typography>
                  )}
                </Box>
              ) : null;

            return (
              <Stack spacing={2}>
                {primaryCard}
                {routedHandles.map((handle) => {
                  const entry = catalogData?.entries?.find((e) => e.handle === handle);
                  const href = viewProviderHref(handle);
                  const template = entry?.template
                    ? (templateMap.get(entry.template) ?? { displayName: entry.template })
                    : null;
                  return (
                    <Card key={handle} variant="outlined">
                      <CardContent sx={{ position: "relative" }}>
                        <Stack
                          direction="row"
                          spacing={0.5}
                          sx={{ position: "absolute", top: 8, right: 8 }}
                        >
                          {canWrite && (
                            <Tooltip title="Change provider" placement="top" arrow>
                              <span>
                                <IconButton
                                  size="small"
                                  color="primary"
                                  disabled={saving}
                                  onClick={() => setRoutedDrawerFor(handle)}
                                  aria-label={`Change routed provider ${entry?.name ?? handle}`}
                                >
                                  <Edit size={16} />
                                </IconButton>
                              </span>
                            </Tooltip>
                          )}
                          {canWrite && effectiveRouting && (
                            <Tooltip title="Remove from routing" placement="top" arrow>
                              <span>
                                <IconButton
                                  size="small"
                                  color="error"
                                  disabled={saving}
                                  onClick={() =>
                                    setRoutingByEnv((prev) => ({
                                      ...prev,
                                      [selectedEnvName]: removeRoutingProvider(
                                        effectiveRouting,
                                        handle,
                                      ),
                                    }))
                                  }
                                  aria-label={`Remove ${entry?.name ?? handle} from routing`}
                                >
                                  <Trash size={16} />
                                </IconButton>
                              </span>
                            </Tooltip>
                          )}
                          {href && (
                            <Tooltip title="View LLM provider" placement="top" arrow>
                              <IconButton
                                size="small"
                                color="primary"
                                component={RouterLink}
                                to={href}
                                aria-label={`View LLM provider ${entry?.name ?? handle} in the organization`}
                              >
                                <ExternalLink size={16} />
                              </IconButton>
                            </Tooltip>
                          )}
                        </Stack>
                        <ProviderDisplay
                          provider={
                            entry
                              ? {
                                name: entry.name ?? handle,
                                template: entry.template,
                                version: entry.version,
                                deployments: entry.deployments,
                                security: entry.security,
                                rateLimiting: entry.rateLimiting,
                                policies: entry.policies?.map(
                                  (name) => guardrailDisplayNames.get(name) ?? name,
                                ),
                              }
                              : { name: handle }
                          }
                          isSelected={false}
                          hideCheckbox
                          templateInfo={template}
                        />
                        {routedCaption(handle)}
                      </CardContent>
                    </Card>
                  );
                })}
                {addProviderButton}
              </Stack>
            );
          })()}
          </Box>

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
