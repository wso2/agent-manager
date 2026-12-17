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

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import {
  normalizePolicyVersionToMajor,
  useLLMPoliciesCatalog,
  type GuardrailDefinition,
} from "@agent-management-platform/api-client";
import type {
  LLMPolicy,
  LLMPolicyPath,
  LLMProviderWithGatewayConfig,
  LLMProviderGatewayConfig,
} from "@agent-management-platform/types";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Box,
  Button,
  Chip,
  Collapse,
  Divider,
  ListingTable,
  SearchBar,
  Skeleton,
  Stack,
  TablePagination,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown, Plus, Search, ShieldAlert } from "@wso2/oxygen-ui-icons-react";
import {
  PolicySelectorDrawer,
  type ParameterValues,
  managedLockReason,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { useOpenApiSpec } from "../hooks/useOpenApiSpec";
import {
  extractResourcesFromSpec,
  getMethodChipColor,
  getResourceKey,
  parseOpenApiSpec,
  type ResourceItem,
} from "../utils/openapiResources";
import { formatPolicyVersion } from "../utils/formatPolicyVersion";
import { z } from "zod";

const PolicyPathSchema = z.object({
  path: z.string(),
  methods: z.array(z.string()),
  params: z.record(z.string(), z.unknown()).optional(),
});

const PolicySchema = z.object({
  name: z.string().min(1),
  version: z.string().min(1),
  paths: z.array(PolicyPathSchema).optional(),
});

const PoliciesPayloadSchema = z.object({
  policies: z.array(PolicySchema),
});

// A saved guardrail uses a catalog item of the same name and major version, so
// the saved version stays consistent with the parameter schema it is edited in.
function matchesSaved(g: GuardrailDefinition, p: LLMPolicy): boolean {
  return (
    g.name === p.name &&
    normalizePolicyVersionToMajor(g.version) ===
      normalizePolicyVersionToMajor(p.version)
  );
}

function isGlobalPath(p: LLMPolicyPath): boolean {
  return p.path === "/*" && (p.methods?.includes("*") ?? false);
}

function pathMatchesResource(
  p: LLMPolicyPath,
  resourcePath: string,
  resourceMethod: string,
): boolean {
  if (p.path !== resourcePath) return false;
  const methods = p.methods ?? [];
  return methods.some(
    (m) => m.toUpperCase() === resourceMethod.toUpperCase(),
  );
}

type DrawerContext =
  | { type: "global" }
  | { type: "resource"; method: string; path: string };

type EditingContext = {
  policyIndex: number;
  pathIndex: number;
  guardrailName: string;
  guardrailVersion: string;
  params: Record<string, unknown>;
  /** The saved guardrail has no installed catalog item; show it read-only. */
  unavailable?: boolean;
  displayName?: string;
};

function UnavailableChip() {
  return (
    <Chip
      label="Not available on this gateway"
      size="small"
      color="warning"
      variant="outlined"
    />
  );
}

export type LLMProviderGuardrailsTabProps = {
  providerData: LLMProviderWithGatewayConfig | null | undefined;
  openapiSpecUrl?: string;
  isLoading?: boolean;
  error?: Error | null;
  onUpdate: (fields: LLMProviderGatewayConfig) => Promise<LLMProviderWithGatewayConfig>;
  isUpdating: boolean;
};

export function LLMProviderGuardrailsTab({
  providerData,
  openapiSpecUrl,
  isLoading = false,
  error: providerError = null,
  onUpdate,
  isUpdating,
}: LLMProviderGuardrailsTabProps) {
  const hasWriteAccess = useFeatureAccess("llm_provider_gateway_guardrail_write");
  // A provider an AI Gateway manages is read only here.
  const canWrite = hasWriteAccess && !providerData?.managed;
  const { orgId } = useParams<{ orgId: string }>();
  const { data: catalogData, error: catalogError } = useLLMPoliciesCatalog(
    orgId,
    true,
    providerData?.uuid,
  );

  const availableGuardrails = useMemo(
    () => catalogData?.data ?? [],
    [catalogData],
  );

  // Unavailable only once the catalog has loaded cleanly, so nothing flashes
  // while it loads or when it fails.
  const catalogReady = Boolean(catalogData) && !catalogError;
  // False when no gateway has reported yet: nothing is flagged unavailable then.
  const availabilityKnown = catalogData?.availabilityKnown ?? true;
  // A catalog row a saved guardrail can be edited against: installed, or while
  // availability is unknown, any row that carries a schema.
  const canEditAgainst = useCallback(
    (g: GuardrailDefinition) =>
      g.status === "installed" ||
      (!availabilityKnown && g.parameters !== undefined),
    [availabilityKnown],
  );
  const isUnavailable = useCallback(
    (p: LLMPolicy) =>
      catalogReady &&
      availabilityKnown &&
      !availableGuardrails.some(
        (g) => g.status === "installed" && matchesSaved(g, p),
      ),
    [catalogReady, availabilityKnown, availableGuardrails],
  );

  const [status, setStatus] = useState<{
    message: string;
    severity: "success" | "error";
  } | null>(null);
  const fallbackOpenapi = providerData?.openapi?.trim() ?? "";
  const {
    text: openapiText,
    isLoading: specLoading,
    error: specError,
  } = useOpenApiSpec(openapiSpecUrl, fallbackOpenapi);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerContext, setDrawerContext] = useState<DrawerContext | null>(null);
  const [editingContext, setEditingContext] = useState<EditingContext | null>(null);
  const [expandedResources, setExpandedResources] = useState<Set<string>>(
    new Set(),
  );
  const [resourcePage, setResourcePage] = useState(0);
  const [resourceSearch, setResourceSearch] = useState("");
  const RESOURCES_PER_PAGE = 10;

  const serverPolicies = useMemo(
    () => providerData?.policies ?? [],
    [providerData?.policies],
  );

  const [localPolicies, setLocalPolicies] = useState<LLMPolicy[]>([]);
  const lastSavedRef = useRef<string | null>(
    JSON.stringify(serverPolicies),
  );

  useEffect(() => {
    setLocalPolicies(serverPolicies);
    lastSavedRef.current = JSON.stringify(serverPolicies);
  }, [serverPolicies]);

  const policies = localPolicies;

  useEffect(() => {
    if (specError) {
      setStatus({
        message: "Failed to load OpenAPI spec.",
        severity: "error",
      });
    }
  }, [specError]);

  const resources = useMemo(() => {
    if (!openapiText.trim()) return [];
    const spec = parseOpenApiSpec(openapiText);
    return spec ? extractResourcesFromSpec(spec) : [];
  }, [openapiText]);

  useEffect(() => { setResourcePage(0); }, [resources]);
  useEffect(() => { setResourcePage(0); }, [resourceSearch]);

  type PolicyEntry = {
    policyIndex: number;
    pathIndex: number;
    policy: LLMPolicy;
    path: LLMPolicyPath;
  };

  const globalEntries = useMemo(() => {
    const entries: PolicyEntry[] = [];
    policies.forEach((policy, pi) => {
      (policy.paths ?? []).forEach((path, pathIdx) => {
        if (isGlobalPath(path)) {
          entries.push({ policyIndex: pi, pathIndex: pathIdx, policy, path });
        }
      });
    });
    return entries;
  }, [policies]);

  const getResourceGuardrails = useCallback(
    (resource: ResourceItem) => {
      const entries: PolicyEntry[] = [];
      policies.forEach((policy, pi) => {
        (policy.paths ?? []).forEach((path, pathIdx) => {
          if (pathMatchesResource(path, resource.path, resource.method)) {
            entries.push({ policyIndex: pi, pathIndex: pathIdx, policy, path });
          }
        });
      });
      return entries;
    },
    [policies],
  );

  const isDirty = useMemo(() => {
    if (lastSavedRef.current === null) return false;
    return JSON.stringify(localPolicies) !== lastSavedRef.current;
  }, [localPolicies]);

  useUnsavedChangesGuard(canWrite && isDirty);

  const handleSave = useCallback(async () => {
    const result = PoliciesPayloadSchema.safeParse({
      policies: localPolicies,
    });
    if (!result.success) {
      const first = result.error.issues[0];
      setStatus({
        message: first?.message ?? "Validation failed",
        severity: "error",
      });
      return;
    }

    try {
      const payload = result.data.policies.map((p) => ({
        ...p,
        paths: p.paths ?? [],
      })) as LLMPolicy[];
      await onUpdate({
        policies: payload,
      });
      lastSavedRef.current = JSON.stringify(localPolicies);
      setStatus({
        message: "Guardrails saved successfully.",
        severity: "success",
      });
    } catch {
      setStatus({
        message: "Failed to save guardrails.",
        severity: "error",
      });
    }
  }, [localPolicies, onUpdate]);

  const handleDiscard = useCallback(() => {
    setLocalPolicies(serverPolicies);
    lastSavedRef.current = JSON.stringify(serverPolicies);
    setStatus(null);
  }, [serverPolicies]);

  const handleAddGuardrail = useCallback(
    (guardrail: GuardrailDefinition, values: ParameterValues) => {
      if (!drawerContext) return;

      const params = (values ?? {}) as Record<string, unknown>;
      const newPath: LLMPolicyPath =
        drawerContext.type === "global"
          ? { path: "/*", methods: ["*"], params }
          : {
              path: drawerContext.path,
              methods: [drawerContext.method],
              params,
            };

      const existingIndex = policies.findIndex(
        (p) => p.name === guardrail.name && p.version === guardrail.version,
      );
      const existing = existingIndex >= 0 ? policies[existingIndex] : undefined;
      const newPolicy: LLMPolicy = {
        name: guardrail.name,
        version: guardrail.version,
        paths: [newPath],
      };

      let nextPolicies: LLMPolicy[];
      if (!existing) {
        // First use of this guardrail: add it as a new policy.
        nextPolicies = [...policies, newPolicy];
      } else {
        // Already added: add this scope to the existing policy, even if the
        // policy already has a path for the same scope.
        nextPolicies = policies.map((p, i) =>
          i === existingIndex
            ? { ...p, paths: [...(p.paths ?? []), newPath] }
            : p,
        );
      }

      setLocalPolicies(nextPolicies);
    },
    [drawerContext, policies],
  );

  const handleRemoveGuardrail = useCallback(
    (policyIndex: number, pathIndex: number) => {
      const policy = policies[policyIndex];
      if (!policy) return;

      const nextPaths = (policy.paths ?? []).filter((_, i) => i !== pathIndex);
      const nextPolicies =
        nextPaths.length === 0
          ? policies.filter((_, i) => i !== policyIndex)
          : policies.map((p, i) =>
              i === policyIndex ? { ...p, paths: nextPaths } : p,
            );

      setLocalPolicies(nextPolicies);
    },
    [policies],
  );

  const handleEditGuardrail = useCallback(
    (_guardrail: GuardrailDefinition, values: ParameterValues) => {
      if (!editingContext) return;

      const params = (values ?? {}) as Record<string, unknown>;
      const nextPolicies = policies.map((p, pi) => {
        if (pi !== editingContext.policyIndex) return p;
        return {
          ...p,
          paths: (p.paths ?? []).map((path, pathIdx) =>
            pathIdx === editingContext.pathIndex
              ? { ...path, params }
              : path,
          ),
        };
      });

      setLocalPolicies(nextPolicies);
    },
    [editingContext, policies],
  );

  const handleOpenDrawer = useCallback((context: DrawerContext) => {
    setDrawerContext(context);
    setEditingContext(null);
    setDrawerOpen(true);
  }, []);

  const handleOpenEditDrawer = useCallback(
    (entry: PolicyEntry) => {
      const guardrailDef = availableGuardrails.find(
        (g) => canEditAgainst(g) && matchesSaved(g, entry.policy),
      );
      if (!guardrailDef && !catalogReady) return;

      const pathEntry = entry.path;
      const context: DrawerContext = isGlobalPath(pathEntry)
        ? { type: "global" }
        : { type: "resource", method: pathEntry.methods[0] ?? "", path: pathEntry.path };

      setDrawerContext(context);
      setEditingContext({
        policyIndex: entry.policyIndex,
        pathIndex: entry.pathIndex,
        guardrailName: entry.policy.name,
        guardrailVersion: entry.policy.version,
        params: (pathEntry.params ?? {}) as Record<string, unknown>,
        unavailable: !guardrailDef,
        displayName: guardrailDef?.displayName,
      });
      setDrawerOpen(true);
    },
    [availableGuardrails, catalogReady, canEditAgainst],
  );

  const handleCloseDrawer = useCallback(() => {
    setDrawerOpen(false);
    setDrawerContext(null);
    setEditingContext(null);
  }, []);

  const handleDrawerSubmit = useCallback(
    (guardrail: GuardrailDefinition, settings: ParameterValues) => {
      if (editingContext) {
        handleEditGuardrail(guardrail, settings);
      } else if (drawerContext) {
        handleAddGuardrail(guardrail, settings);
      }
      handleCloseDrawer();
    },
    [drawerContext, editingContext, handleAddGuardrail, handleEditGuardrail, handleCloseDrawer],
  );

  // An item of the saved guardrail's name and major opens for editing.
  const matchEdit = useCallback(
    (g: GuardrailDefinition) =>
      canEditAgainst(g) &&
      editingContext !== null &&
      matchesSaved(g, {
        name: editingContext.guardrailName,
        version: editingContext.guardrailVersion,
      } as LLMPolicy),
    [editingContext, canEditAgainst],
  );

  const getDisplayName = useCallback(
    (p: LLMPolicy): string => {
      const def = availableGuardrails.find(
        (g: GuardrailDefinition) => matchesSaved(g, p),
      );
      return def?.displayName ?? p.name;
    },
    [availableGuardrails],
  );

  const filteredResources = useMemo(() => {
    if (!resourceSearch.trim()) return resources;
    const q = resourceSearch.toLowerCase();
    return resources.filter(
      (r) =>
        r.path.toLowerCase().includes(q) ||
        r.method.toLowerCase().includes(q) ||
        (r.summary ?? "").toLowerCase().includes(q),
    );
  }, [resources, resourceSearch]);

  const pagedResources = useMemo(
    () => filteredResources.slice(
      resourcePage * RESOURCES_PER_PAGE,
      (resourcePage + 1) * RESOURCES_PER_PAGE,
    ),
    [filteredResources, resourcePage],
  );

  if (isLoading) {
    return (
      <Stack spacing={3}>
        <Skeleton variant="rounded" height={120} />
        <Skeleton variant="rounded" height={200} />
      </Stack>
    );
  }

  if (!providerData && !providerError) {
    return null;
  }

  return (
    <Box sx={{ display: "flex", flexDirection: "column", height: "100%" }}>
      <Box sx={{ flex: 1, overflowY: "auto", pb: 2 }}>
        <Stack spacing={3}>
          {providerData?.managed && (
            <Alert severity="info">{managedLockReason(providerData.managed)}</Alert>
          )}
          {providerError && (
            <Alert severity="error" sx={{ width: "100%" }}>
              {providerError instanceof Error
                ? providerError.message
                : "Failed to load provider."}
            </Alert>
          )}

          <Collapse
            in={!!status && (status.severity === "error" || !isDirty)}
            timeout={300}
          >
            {status && (
              <Alert
                severity={status.severity}
                onClose={() => setStatus(null)}
                sx={{ width: "100%" }}
              >
                {status.message}
              </Alert>
            )}
          </Collapse>

          <Stack spacing={3}>
            <Box>
              <Typography variant="h6" component="h2" sx={{ mb: 0.5 }}>
                Global Guardrails
              </Typography>
              <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                Applies for all resources
              </Typography>
              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                {globalEntries.map((entry) => (
                  <Stack
                    key={`${entry.policyIndex}-${entry.pathIndex}`}
                    direction="row"
                    spacing={0.5}
                    alignItems="center"
                  >
                    <Chip
                      label={`${getDisplayName(entry.policy)} (${formatPolicyVersion(entry.policy.version)})`}
                      color="warning"
                      variant="outlined"
                      onClick={canWrite ? () => handleOpenEditDrawer(entry) : undefined}
                      onDelete={
                        canWrite
                          ? () => handleRemoveGuardrail(entry.policyIndex, entry.pathIndex)
                          : undefined
                      }
                      disabled={isUpdating}
                      sx={{ cursor: canWrite ? "pointer" : undefined }}
                    />
                    {isUnavailable(entry.policy) && <UnavailableChip />}
                  </Stack>
                ))}
                {canWrite && (
                <Button
                  variant="contained"
                  size="small"
                  startIcon={<Plus size={16} />}
                  onClick={() => handleOpenDrawer({ type: "global" })}
                  disabled={isUpdating}
                >
                  Add guardrail
                </Button>
                )}
              </Stack>
            </Box>

            <Box>
              <Typography variant="h6" component="h2" sx={{ mb: 2 }}>
                Resource-wise Guardrails
              </Typography>
              {specLoading ? (
                <Stack direction="row" spacing={1} alignItems="center" sx={{ py: 2 }}>
                  <Skeleton variant="circular" width={16} height={16} />
                  <Typography variant="body2" color="text.secondary">
                    Loading OpenAPI spec…
                  </Typography>
                </Stack>
              ) : resources.length === 0 ? (
                <ListingTable.Container>
                  <ListingTable.EmptyState
                    illustration={<ShieldAlert size={64} />}
                    title="No resources found"
                    description="Add an OpenAPI specification to define resources for resource-wise guardrails."
                  />
                </ListingTable.Container>
              ) : (
                <Box>
                  <SearchBar
                    placeholder="Search resources"
                    size="small"
                    width="standard"
                    value={resourceSearch}
                    onChange={(e) => setResourceSearch(e.target.value)}
                    sx={{ mb: 1 }}
                  />
                  {filteredResources.length === 0 ? (
                    <ListingTable.Container>
                      <ListingTable.EmptyState
                        illustration={<Search size={64} />}
                        title="No resources match your search"
                        description="Try a different keyword or clear the search filter."
                      />
                    </ListingTable.Container>
                  ) : (
                  <Stack spacing={0}>
                    {pagedResources.map((resource) => {
                      const key = getResourceKey(resource);
                      const isExpanded = expandedResources.has(key);
                      const resourceGuardrails = getResourceGuardrails(resource);
                      return (
                        <Accordion
                          key={key}
                          expanded={isExpanded}
                          onChange={(_, exp) =>
                            setExpandedResources((prev) => {
                              const next = new Set(prev);
                              if (exp) next.add(key);
                              else next.delete(key);
                              return next;
                            })
                          }
                          disableGutters
                        >
                          <AccordionSummary expandIcon={<ChevronDown size={18} />}>
                            <Stack
                              direction="row"
                              alignItems="center"
                              spacing={1}
                            >
                              <Chip
                                label={resource.method}
                                size="small"
                                variant="outlined"
                                color={getMethodChipColor(resource.method)}
                                sx={{ minWidth: 72, justifyContent: "center" }}
                              />
                              <Typography variant="body2">{resource.path}</Typography>
                            </Stack>
                          </AccordionSummary>
                          <AccordionDetails>
                            <Typography variant="subtitle2" sx={{ mb: 1 }}>
                              Guardrails
                            </Typography>
                            <Stack
                              direction="row"
                              spacing={1}
                              flexWrap="wrap"
                              useFlexGap
                              sx={{ mb: 1 }}
                            >
                              {resourceGuardrails.length === 0 ? (
                                <Typography variant="body2" color="text.secondary">
                                  No guardrails added yet.
                                </Typography>
                              ) : (
                                resourceGuardrails.map((entry) => (
                                  <Stack
                                    key={`${resource.path}-${entry.policyIndex}-${entry.pathIndex}`}
                                    direction="row"
                                    spacing={0.5}
                                    alignItems="center"
                                  >
                                  <Chip
                                    label={`${getDisplayName(entry.policy)} (${formatPolicyVersion(entry.policy.version)})`}
                                    color="warning"
                                    variant="outlined"
                                    onClick={
                                      canWrite ? () => handleOpenEditDrawer(entry) : undefined
                                    }
                                    onDelete={
                                      canWrite
                                        ? () =>
                                            handleRemoveGuardrail(
                                              entry.policyIndex,
                                              entry.pathIndex,
                                            )
                                        : undefined
                                    }
                                    disabled={isUpdating}
                                    sx={{ cursor: canWrite ? "pointer" : undefined }}
                                  />
                                    {isUnavailable(entry.policy) && <UnavailableChip />}
                                  </Stack>
                                ))
                              )}
                            </Stack>
                            {canWrite && (
                            <Button
                              variant="outlined"
                              size="small"
                              startIcon={<Plus size={16} />}
                              onClick={() =>
                                handleOpenDrawer({
                                  type: "resource",
                                  method: resource.method,
                                  path: resource.path,
                                })
                              }
                              disabled={isUpdating}
                            >
                              Add guardrail
                            </Button>
                            )}
                          </AccordionDetails>
                        </Accordion>
                      );
                    })}
                  </Stack>
                  )}
                  {filteredResources.length > RESOURCES_PER_PAGE && (
                    <TablePagination
                      component="div"
                      count={filteredResources.length}
                      page={resourcePage}
                      rowsPerPage={RESOURCES_PER_PAGE}
                      rowsPerPageOptions={[RESOURCES_PER_PAGE]}
                      onPageChange={(_e, newPage) => setResourcePage(newPage)}
                    />
                  )}
                </Box>
              )}
            </Box>
          </Stack>
        </Stack>
      </Box>

      {canWrite && (
      <>
      <Divider />
      <Stack direction="row" spacing={1.5} justifyContent="flex-end" sx={{ pt: 2 }}>
        <Button
          variant="outlined"
          onClick={handleDiscard}
          disabled={!isDirty || isUpdating}
        >
          Discard
        </Button>
        <Button
          variant="contained"
          onClick={() => void handleSave()}
          disabled={!isDirty || isUpdating}
        >
          {isUpdating ? "Saving..." : "Save"}
        </Button>
      </Stack>
      </>
      )}

      <PolicySelectorDrawer
        open={canWrite && drawerOpen}
        onClose={handleCloseDrawer}
        onSubmit={handleDrawerSubmit}
        providerId={providerData?.uuid}
        catalogData={catalogData}
        policyNoun="guardrail"
        loadingLabel="Loading guardrails..."
        searchPlaceholder="Search guardrails"
        catalogErrorLabel="Failed to load guardrails."
        emptySearchTitle="No guardrails match your search"
        emptyCatalogTitle="No guardrails available"
        emptyCatalogDescription="No guardrail policies are available in the catalog."
        existingSettings={editingContext?.params}
        unavailablePolicy={
          editingContext?.unavailable
            ? {
                name: editingContext.guardrailName,
                displayName: editingContext.displayName,
              }
            : undefined
        }
        matchEdit={matchEdit}
        editPolicyKey={
          editingContext
            ? `${editingContext.guardrailName}@${editingContext.guardrailVersion}`
            : undefined
        }
        title={editingContext ? "Edit Guardrail" : "Guardrails"}
        subtitle={
          editingContext
            ? "Update the guardrail configuration."
            : "Choose a guardrail to configure advanced options."
        }
        minWidth={600}
        maxWidth={600}
      />
    </Box>
  );
}
