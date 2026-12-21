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

import React from "react";
import { Box, Button, Card, CardContent, IconButton, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Edit, ExternalLink, Plus, Trash } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink, generatePath } from "react-router-dom";
import {
  absoluteRouteMap,
  type ListCatalogLLMProvidersResponse,
  type ProviderConfig,
} from "@agent-management-platform/types";
import { ProviderDisplay } from "../Configure/subComponents/ProviderDisplay";
import { EmptyConfigCard } from "../Configure/subComponents/EmptyConfigCard";
import { RoutingSection } from "../Configure/subComponents/RoutingSection";
import { RoutingSummary } from "../Configure/subComponents/RoutingSummary";
import {
  canBeRoutingPrimary,
  removeRoutingProvider,
  routedModelsByProvider,
} from "../utils/routing";
import { ProviderSelectDrawers } from "./ProviderSelectDrawers";
import type { LLMConfigDraftState } from "./useLLMConfigDraft";
import type { LLMProviderOptions } from "./useLLMProviderOptions";

export interface LLMProviderSectionProps {
  orgId: string | undefined;
  canWrite: boolean;
  /** A save in flight: nothing edits the routing meanwhile. */
  saving: boolean;
  selectedEnvName: string;
  catalogData: ListCatalogLLMProvidersResponse | undefined;
  /** The saved provider configuration of the selected environment. */
  providerConfig: ProviderConfig | undefined;
  draft: LLMConfigDraftState;
  options: LLMProviderOptions;
  providerDrawerOpen: boolean;
  setProviderDrawerOpen: (open: boolean) => void;
  /** The handle of the routed provider whose card's change drawer is open. */
  routedDrawerFor: string | null;
  setRoutedDrawerFor: (handle: string | null) => void;
  addProviderOpen: boolean;
  setAddProviderOpen: (open: boolean) => void;
}

/**
 * The provider of the selected environment: a card for the main provider, one for each other
 * provider the routing sends requests to, a button to add one to the routing, the drawers that
 * pick them, and the routing itself.
 */
export const LLMProviderSection: React.FC<LLMProviderSectionProps> = ({
  orgId,
  canWrite,
  saving,
  selectedEnvName,
  catalogData,
  providerConfig,
  draft,
  options,
  providerDrawerOpen,
  setProviderDrawerOpen,
  routedDrawerFor,
  setRoutedDrawerFor,
  addProviderOpen,
  setAddProviderOpen,
}) => {
  const { pendingProviderByEnv, setRoutingByEnv, handleSelectProvider } = draft;
  const {
    catalogProvider,
    templateMap,
    templateDisplayName,
    templateLogo,
    providers,
    guardrailDisplayNames,
    effectiveRouting,
    routingPrimary,
    routingCandidates,
    routedSwapCandidates,
    addProviderCandidates,
  } = options;

  return (
    <>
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
          disabled={saving}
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
    </>
  );
};
