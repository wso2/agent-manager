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

import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Box, Button, Chip, Stack, TablePagination, Tooltip } from "@wso2/oxygen-ui";
import { ServerCog, Trash, LockOpen } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  modelErrorFromError,
  useDeleteLLMProvider,
  useLLMProvidersModelsOnly,
  useListLLMProviders,
  useDetachLLMProvider,
  useListLLMProviderTemplates,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  LLM_PROVIDER_USED_BY_MODELS,
  ManagedBadge,
  managedLockReason,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
} from "@agent-management-platform/views";
import { useFeatureAccess, useResourceAccess } from "@agent-management-platform/feature-management";
import {
  ProviderUsedByModelsDialog,
  type ProviderUsedByModelsRefusal,
} from "./ModelUsage/ProviderUsedByModelsDialog";

interface LLMProviderTableProps {
  /** CTA shown in the empty state; the page owns how a provider gets created. */
  createAction?: ReactNode;
}

export function LLMProviderTable({ createAction }: LLMProviderTableProps) {
  const navigate = useNavigate();
  const { orgId } = useParams<{ orgId: string }>();
  const [searchValue, setSearchValue] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  const { addConfirmation } = useConfirmationDialog();
  const { canWrite } = useResourceAccess("llm_provider");
  // Detaching is gated by the delete permission, which write alone does not imply.
  const canDelete = useFeatureAccess("llm_provider_delete");
  // Which providers are Models only, in one request; none while the AI Gateway is off.
  const { modelsOnly } = useLLMProvidersModelsOnly(
    { orgName: orgId },
    { enabled: useFeatureAccess("llm_provider_gateway_read") },
  );

  const { data: providersList, isLoading, error } = useListLLMProviders({ orgName: orgId });

  // A delete refused because Models target the provider opens its own dialog.
  const { mutate: deleteProvider } = useDeleteLLMProvider({
    quietCodes: [LLM_PROVIDER_USED_BY_MODELS],
  });
  const [refusal, setRefusal] = useState<ProviderUsedByModelsRefusal | null>(null);
  const { mutate: detachProvider } = useDetachLLMProvider();

  const { data: templatesData } = useListLLMProviderTemplates({
    orgName: orgId,
  });

  const templateLogoMap = useMemo<Record<string, string>>(() => {
    if (!templatesData?.templates) return {};
    return templatesData.templates.reduce<Record<string, string>>((acc, t) => {
      const logoUrl = (t.metadata as { logoUrl?: string } | undefined)?.logoUrl;
      if (logoUrl) acc[t.id] = logoUrl;
      return acc;
    }, {});
  }, [templatesData]);

  const templateDisplayNameMap = useMemo<Record<string, string>>(() => {
    if (!templatesData?.templates) return {};
    return templatesData.templates.reduce<Record<string, string>>((acc, t) => {
      if (t.name) acc[t.id] = t.name;
      return acc;
    }, {});
  }, [templatesData]);

  const providers = useMemo(() => providersList?.providers ?? [], [providersList]);

  const filteredProviders = useMemo(() => {
    const term = searchValue.trim().toLowerCase();
    if (!term) return providers;
    return providers.filter((p) => {
      const displayName = p.name ?? (p as { displayName?: string }).displayName ?? "";
      const templateName = templateDisplayNameMap[p.template] ?? p.template;
      const haystack = [
        displayName,
        p.name,
        (p as { displayName?: string }).displayName,
        p.id,
        p.template,
        templateName,
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return haystack.includes(term);
    });
  }, [providers, searchValue, templateDisplayNameMap]);

  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= filteredProviders.length) {
      setPage(0);
    }
  }, [filteredProviders.length, page, rowsPerPage]);

  const paginated = filteredProviders.slice(page * rowsPerPage, page * rowsPerPage + rowsPerPage);

  return (
    <ResourceListShell
      resourceName="llm-providers"
      contentSpacing={1}
      searchValue={searchValue}
      onSearchChange={setSearchValue}
      searchPlaceholder="Search providers"
      error={error}
      isLoading={isLoading}
      isEmpty={!providers.length}
      isSearchEmpty={!filteredProviders.length}
      emptyState={{
        illustration: <ServerCog size={64} />,
        title: "No LLM service providers yet",
        description: "Add an LLM service provider for your agents to call.",
        action: createAction,
      }}
      searchEmptyState={{
        illustration: <ServerCog size={64} />,
        title: "No providers match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    >
      <Stack>
        <ResourceTable>
          <ResourceTable.Head>
            <ResourceTable.Row variant="table">
              <ResourceTable.Cell width="300px">Name</ResourceTable.Cell>
              <ResourceTable.Cell align="left" width="120px">
                Template
              </ResourceTable.Cell>
              <ResourceTable.Cell width="140px" align="right">
                Last Updated
              </ResourceTable.Cell>
            </ResourceTable.Row>
          </ResourceTable.Head>
          <ResourceTable.Body>
            {paginated.map((provider) => {
              const displayName =
                provider.name ??
                (provider as { displayName?: string }).displayName ??
                provider.uuid;
              const templateDisplayName =
                templateDisplayNameMap[provider.template] ?? provider.template;
              return (
                <ResourceTable.Row
                  key={provider.uuid}
                  hover
                  clickable
                  onClick={() =>
                    navigate(
                      generatePath(
                        absoluteRouteMap.children.org.children.llmProviders.children.view.path,
                        // The core addresses a provider by its handle.
                        { orgId, providerId: provider.id },
                      ),
                    )
                  }
                  sx={canWrite ? RESOURCE_ROW_ACTIONS_SX : undefined}
                >
                  {/* Name */}
                  <ResourceTable.Cell>
                    <Stack direction="row" alignItems="center" spacing={1}>
                      <ResourceTable.Name name={displayName} />
                      <ManagedBadge managed={provider.managed} />
                      {modelsOnly.has(provider.id) && (
                        <Chip label="Models only" size="small" variant="outlined" color="info" />
                      )}
                    </Stack>
                  </ResourceTable.Cell>

                  <ResourceTable.Cell align="left">
                    <Chip
                      label={templateDisplayName}
                      size="small"
                      icon={
                        templateLogoMap[provider.template] ? (
                          <Box
                            component="img"
                            src={templateLogoMap[provider.template]}
                            alt={provider.template}
                            sx={{
                              width: 14,
                              height: 14,
                              objectFit: "contain",
                              bgcolor: "common.white",
                              flexShrink: 0,
                              borderRadius: 1,
                            }}
                          />
                        ) : undefined
                      }
                      variant="outlined"
                      sx={{ maxWidth: 130 }}
                    />
                  </ResourceTable.Cell>
                  {/* Status + hover actions */}
                  <ResourceTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                    <Stack
                      direction="row"
                      alignItems="center"
                      spacing={1}
                      justifyContent="flex-end"
                    >
                      {provider.createdAt && (
                        <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                          {formatRelativeTime(provider.createdAt)}
                        </ResourceTable.Time>
                      )}
                      {/* In the tab order even while hidden: tabbing to it reveals it. */}
                      {canWrite && (
                        <Box className={RESOURCE_ROW_ACTIONS} sx={{ display: "flex", gap: 1 }}>
                          {provider.managed && canDelete && (
                            <Button
                              variant="outlined"
                              size="small"
                              startIcon={<LockOpen size={14} />}
                              onClick={() =>
                                addConfirmation({
                                  analytics: { entity: "llm-provider", action: "detach" },
                                  title: "Detach LLM Provider",
                                  description: `${provider.managed?.managerDisplayName} stops managing this provider and it becomes yours to change or delete. A later import of the same name from ${provider.managed?.sourceLabel} is refused.`,
                                  confirmButtonText: "Detach",
                                  confirmButtonIcon: <LockOpen size={16} />,
                                  onConfirm: () =>
                                    detachProvider({ orgName: orgId, providerId: provider.id }),
                                })
                              }
                            >
                              Detach
                            </Button>
                          )}
                          <Tooltip
                            title={provider.managed ? managedLockReason(provider.managed) : ""}
                          >
                            <span>
                              <Button
                                variant="outlined"
                                color="error"
                                size="small"
                                disabled={Boolean(provider.managed)}
                                startIcon={<Trash size={14} />}
                                onClick={() =>
                                  addConfirmation({
                                    analytics: { entity: "llm-provider", action: "delete" },
                                    title: "Delete LLM Provider",
                                    description:
                                      "Are you sure you want to delete this provider? This action cannot be undone.",
                                    confirmButtonText: "Delete",
                                    confirmButtonColor: "error",
                                    confirmButtonIcon: <Trash size={16} />,
                                    onConfirm: () =>
                                      deleteProvider(
                                        { orgName: orgId, providerId: provider.id },
                                        {
                                          onError: (err) => {
                                            const refused = modelErrorFromError(err);
                                            if (refused?.code !== LLM_PROVIDER_USED_BY_MODELS) {
                                              return;
                                            }
                                            setRefusal({
                                              providerHandle: provider.id,
                                              providerName: provider.name || provider.id,
                                              message: refused.message,
                                            });
                                          },
                                        },
                                      ),
                                  })
                                }
                              >
                                Delete
                              </Button>
                            </span>
                          </Tooltip>
                        </Box>
                      )}
                    </Stack>
                  </ResourceTable.Cell>
                </ResourceTable.Row>
              );
            })}
          </ResourceTable.Body>
        </ResourceTable>
      </Stack>
      {filteredProviders.length > 5 && (
        <TablePagination
          component="div"
          count={filteredProviders.length}
          page={page}
          rowsPerPage={rowsPerPage}
          onPageChange={(_e, newPage) => setPage(newPage)}
          onRowsPerPageChange={(e) => {
            setRowsPerPage(parseInt(e.target.value, 10));
            setPage(0);
          }}
          rowsPerPageOptions={[5, 10, 25]}
        />
      )}
      <ProviderUsedByModelsDialog
        orgName={orgId}
        refusal={refusal}
        onClose={() => setRefusal(null)}
      />
    </ResourceListShell>
  );
}
