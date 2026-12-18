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
import { generatePath, useLocation, useNavigate } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Form,
  ListingTable,
  CircularProgress,
  SearchBar,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { AlertTriangle, Edit, Link, Search, ServerCog } from "@wso2/oxygen-ui-icons-react";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  returnToState,
  TextInput,
} from "@agent-management-platform/views";
import {
  absoluteRouteMap,
  INPUT_LIMITS,
  type LLMPolicy,
  type LLMRoutingConfig,
} from "@agent-management-platform/types";
import {
  useCreateAgentModelConfig,
  useGetAgent,
  useListAgentModelConfigs,
  useListAllCatalogLLMProviders,
  useListLLMProviderTemplates,
} from "@agent-management-platform/api-client";
import {
  getErrorMessage,
  PolicyListSection,
  type PolicySelection as GuardrailSelection,
  useOrgEnvironmentsState,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { ConfigNameSection } from "./ConfigNameSection";
import { ProviderDisplay } from "./ProviderDisplay";
import { RoutingSection } from "./RoutingSection";
import { routingForRequest, routingProblem, sharesGateway } from "../../utils/routing";
import {
  ENV_VAR_KEYS,
  generateEnvVarNames,
  generateConfigName,
  randomNameSuffix,
  type EnvVarKey,
} from "../../utils/envConfig";

const ENV_VAR_DESCRIPTIONS: Record<EnvVarKey, string> = {
  url: "Base URL of the LLM provider",
  apikey: "API key for authenticating with the LLM provider",
};

export interface AddLLMConfigPanelProps {
  /** Controls the right-side drawer's visibility. */
  open: boolean;
  orgId?: string;
  projectId?: string;
  agentId?: string;
  /** Called on Cancel/close and after a successful create. */
  onClose: () => void;
}

/**
 * The "Add model configuration" flow, as a right-side drawer like the tool
 * configuration's: pick a catalog LLM service provider, then the same drawer shows
 * it with its guardrails, the configuration name and the env var names. The
 * provider is mapped to every environment it is deployed in; a different provider
 * per environment is chosen afterwards on the configuration's own page.
 */
// [agent-model-binding] Choosing a Model instead of a provider (ModelConfig/ModelConfigForm,
// hooks/useModelsAvailable) is held for the next cut. Uncomment those files to restore.
export function AddLLMConfigPanel({
  open,
  orgId,
  projectId,
  agentId,
  onClose,
}: AddLLMConfigPanelProps) {
  const navigate = useNavigate();
  const location = useLocation();
  // The agent shown now: a create that finishes after the user switched agents
  // must not take them back to the agent that submitted it.
  const currentAgentRef = useRef(agentId);
  currentAgentRef.current = agentId;

  const { data: agent, isLoading: isLoadingAgent } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  const isExternal = agent?.provisioning?.type === "external";

  const {
    environments,
    isLoading: isLoadingEnvironments,
    isError: environmentsError,
  } = useOrgEnvironmentsState(orgId);
  // Only while open: the page keeps the drawer mounted when it is closed. Every page of
  // the catalog, so the search and the deployment filter see all of it.
  const {
    data: catalogData,
    isLoading: isLoadingProviders,
    error: catalogError,
  } = useListAllCatalogLLMProviders({ orgName: orgId }, undefined, { enabled: open });
  const { data: templatesData } = useListLLMProviderTemplates(
    { orgName: orgId },
    undefined,
    { enabled: open },
  );
  const { data: existingConfigsList } = useListAgentModelConfigs(
    { orgName: orgId, projName: projectId, agentName: agentId },
    { limit: 1000, offset: 0 },
  );

  const templateMap = useMemo(() => {
    const map = new Map<string, { displayName: string; logoUrl?: string }>();
    for (const t of templatesData?.templates ?? []) {
      map.set(t.name, { displayName: t.name, logoUrl: t.metadata?.logoUrl });
      map.set(t.id, { displayName: t.name, logoUrl: t.metadata?.logoUrl });
    }
    return map;
  }, [templatesData]);

  const providers = useMemo(() => catalogData?.entries ?? [], [catalogData]);

  const [selectedUuid, setSelectedUuid] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [guardrails, setGuardrails] = useState<GuardrailSelection[]>([]);
  // Multi-provider routing; null sends every request to the selected provider.
  const [routing, setRouting] = useState<LLMRoutingConfig | null>(null);
  const [configName, setConfigName] = useState("");
  // The generated name stays read-only until the user unlocks it to rename it.
  const [configNameEditable, setConfigNameEditable] = useState(false);
  // Drawn once per opening, so the suggested name does not change under the user.
  const [nameSuffix, setNameSuffix] = useState(() => randomNameSuffix());
  const [envVarNames, setEnvVarNames] = useState<Record<EnvVarKey, string>>(() =>
    generateEnvVarNames(""),
  );
  const envVarNamesEditedRef = useRef(false);

  const createConfig = useCreateAgentModelConfig();

  const isDirty = open && (selectedUuid !== null || configName.trim() !== "");
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  // Reset to a clean slate every time the drawer opens.
  useEffect(() => {
    if (!open) return;
    setSelectedUuid(null);
    setSearch("");
    setGuardrails([]);
    setRouting(null);
    setConfigNameEditable(false);
    setNameSuffix(randomNameSuffix());
    envVarNamesEditedRef.current = false;
    setConfigName("");
    setEnvVarNames(generateEnvVarNames(""));
    createConfig.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- reset only when the drawer opens
  }, [open]);

  const selected = useMemo(
    () => providers.find((p) => p.uuid === selectedUuid) ?? null,
    [providers, selectedUuid],
  );

  // The environments the provider is deployed in: the configuration is mapped to
  // each of them, as the service refuses an environment without a deployment.
  // The catalog names a deployment's environment by name, or by its UUID when the
  // service could not resolve the name, so match either and show the name.
  const withEnvNames = useCallback(
    <T extends { deployments?: { environmentName?: string }[] }>(provider: T): T => ({
      ...provider,
      deployments: provider.deployments?.map((d) => {
        const env = environments.find(
          (e) => e.name === d.environmentName || (e.id && e.id === d.environmentName),
        );
        return env ? { ...d, environmentName: env.name } : d;
      }),
    }),
    [environments],
  );

  const targetEnvs = useMemo(() => {
    if (!selected) return [];
    const deployedIn = new Set(
      (withEnvNames(selected).deployments ?? [])
        .map((d) => d.environmentName)
        .filter((name): name is string => Boolean(name)),
    );
    return environments.filter((env) => deployedIn.has(env.name));
  }, [environments, selected, withEnvNames]);

  // The providers routing may target: deployed, in every environment the configuration is
  // mapped to, on a gateway that serves the selected provider there, since each environment's
  // proxy reaches them through their routes on its own gateway.
  const routingCandidates = useMemo(() => {
    if (!selected) return [];
    const primary = withEnvNames(selected);
    return providers.filter((p) => {
      const candidate = withEnvNames(p);
      return targetEnvs.every((env) =>
        sharesGateway(primary, candidate, (name) => name === env.name),
      );
    });
  }, [providers, selected, targetEnvs, withEnvNames]);

  const filteredProviders = useMemo(() => {
    const query = search.trim().toLowerCase();
    if (!query) return providers;
    return providers.filter(
      (p) =>
        p.name.toLowerCase().includes(query) ||
        (p.template ?? "").toLowerCase().includes(query) ||
        (templateMap.get(p.template ?? "")?.displayName ?? "").toLowerCase().includes(query),
    );
  }, [providers, search, templateMap]);

  // Auto-generate env var names from the provider's template until the user edits them.
  useEffect(() => {
    if (envVarNamesEditedRef.current) return;
    setEnvVarNames(generateEnvVarNames(selected ? (selected.template ?? selected.handle) : ""));
  }, [selected]);

  const suggestedConfigName = useMemo(() => {
    if (!selected) return "";
    const existingNames = (existingConfigsList?.configs ?? []).map((c) => c.name);
    return generateConfigName(
      selected.name || selected.handle,
      "llm",
      nameSuffix,
      existingNames,
    );
  }, [selected, existingConfigsList, nameSuffix]);

  // Auto-populate the config name until the user renames it.
  useEffect(() => {
    if (configNameEditable) return;
    setConfigName(suggestedConfigName);
  }, [suggestedConfigName, configNameEditable]);

  const selectProvider = (uuid: string | null) => {
    setSelectedUuid(uuid);
    // Another provider's gateways may not support the guardrails already chosen.
    setGuardrails([]);
    // Routing starts from the primary provider, so a new one starts it over.
    setRouting(null);
    // A new provider gets a new generated name, even after a rename.
    setConfigNameEditable(false);
  };

  const handleSave = useCallback(() => {
    if (!orgId || !projectId || !agentId || !selected || targetEnvs.length === 0) return;

    const policies: LLMPolicy[] = guardrails.map((g) => ({
      name: g.name,
      version: g.version,
      paths: [{ path: "/*", methods: ["*"], params: g.settings ?? {} }],
    }));
    const envMappings: Record<
      string,
      {
        providerName: string;
        configuration: { policies?: LLMPolicy[] };
        routing?: LLMRoutingConfig;
      }
    > = {};
    for (const env of targetEnvs) {
      envMappings[env.name] = {
        providerName: selected.handle,
        configuration: { policies: policies.length > 0 ? policies : undefined },
        routing: routing ? routingForRequest(routing) : undefined,
      };
    }

    const environmentVariables = !isExternal
      ? ENV_VAR_KEYS.map((key) => ({ key, name: (envVarNames[key] ?? "").trim() })).filter(
          (envVar) => envVar.name.length > 0,
        )
      : [];

    createConfig.mutate(
      {
        params: { orgName: orgId, projName: projectId, agentName: agentId },
        body: {
          name: configName.trim() || suggestedConfigName,
          type: "llm" as const,
          envMappings,
          environmentVariables:
            environmentVariables.length > 0 ? environmentVariables : undefined,
        },
      },
      {
        onSuccess: (data) => {
          // Closing the drawer drops ?add from the URL while the form still
          // counts as dirty, so it runs unguarded like the redirect below.
          if (!data?.uuid) {
            allowNavigation(onClose);
            return;
          }
          // The one-time API key per environment is only in the create response, so
          // pass it on for the configuration's page to show.
          const authInfoByEnv: Record<
            string,
            { type: string; in: string; name: string; value?: string }
          > = {};
          for (const [envName, mapping] of Object.entries(data.envMappings ?? {})) {
            if (mapping.configuration?.authInfo) {
              authInfoByEnv[envName] = mapping.configuration.authInfo;
            }
          }
          // The configuration is created either way; it is listed on that agent.
          if (currentAgentRef.current !== agentId) return;
          // Land on the new configuration with its connect panel open.
          allowNavigation(() => {
            onClose();
            navigate(
              generatePath(
                absoluteRouteMap.children.org.children.projects.children.agents.children
                  .configure.children.llmProviders.children.view.path,
                { orgId, projectId, agentId, configId: encodeURIComponent(data.uuid) },
              ),
              { state: { openEnvPanel: true, authInfoByEnv } },
            );
          });
        },
      },
    );
  }, [
    orgId,
    projectId,
    agentId,
    selected,
    targetEnvs,
    guardrails,
    routing,
    isExternal,
    envVarNames,
    configName,
    suggestedConfigName,
    createConfig,
    onClose,
    navigate,
    allowNavigation,
  ]);

  // Cancel, the close icon and the backdrop discard the form on purpose. Closing
  // drops ?add from the URL, which the unsaved-changes guard would take for leaving
  // the page, so it runs unguarded.
  // Not while a create is pending: its success would navigate from a dismissed drawer.
  const dismiss = useCallback(() => {
    if (createConfig.isPending) return;
    allowNavigation(onClose);
  }, [createConfig.isPending, allowNavigation, onClose]);

  const canSave =
    !isLoadingAgent &&
    Boolean(selected) &&
    targetEnvs.length > 0 &&
    (routing === null || routingProblem(routing) === undefined) &&
    !createConfig.isPending &&
    !isLoadingEnvironments;

  const addProviderButton = orgId ? (
    <Button
      variant="contained"
      size="small"
      startIcon={<Link size={16} />}
      onClick={() =>
        navigate(
          generatePath(absoluteRouteMap.children.org.children.llmProviders.children.add.path, {
            orgId,
          }),
          { state: returnToState(location) },
        )
      }
    >
      Add LLM service provider
    </Button>
  ) : undefined;

  return (
    <DrawerWrapper open={open} onClose={dismiss} minWidth={740}>
      <DrawerHeader icon={<Link size={24} />} title="Add model configuration" onClose={dismiss} />
      <DrawerContent>
        <Stack spacing={3}>
          {createConfig.isError ? (
            <Alert severity="error" icon={<AlertTriangle size={18} />} onClose={createConfig.reset}>
              {getErrorMessage(createConfig.error) ||
                "Failed to create model configuration. Please try again."}
            </Alert>
          ) : null}

          {!selected ? (
            /* Step 1 — pick an LLM service provider from the catalog. */
            <Stack spacing={1}>
              <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
                Choose the LLM service provider for this agent.
              </Typography>
              <SearchBar
                placeholder="Search providers"
                size="small"
                fullWidth
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                sx={{ mb: 1 }}
              />
              <Stack spacing={1} sx={{ overflowY: "auto" }}>
                {isLoadingProviders ? (
                  <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 232 }}>
                    <CircularProgress aria-label="Loading LLM service providers" />
                  </Box>
                ) : catalogError && !catalogData ? (
                  <Alert severity="error" icon={<AlertTriangle size={18} />}>
                    {getErrorMessage(catalogError) || "Could not load the LLM service providers."}
                  </Alert>
                ) : providers.length === 0 ? (
                  <ListingTable.Container>
                    <ListingTable.EmptyState
                      illustration={<ServerCog size={64} />}
                      title="No LLM service providers available"
                      description="No LLM service providers found in the catalog. Add one from the organization LLM providers page first."
                      action={addProviderButton}
                    />
                  </ListingTable.Container>
                ) : filteredProviders.length === 0 ? (
                  <ListingTable.Container>
                    <ListingTable.EmptyState
                      illustration={<Search size={64} />}
                      title="No service providers match your search"
                      description="Try a different keyword or clear the search filter."
                    />
                  </ListingTable.Container>
                ) : (
                  filteredProviders.map((p) => (
                    <Form.CardButton
                      key={p.uuid}
                      selected={false}
                      onClick={() => selectProvider(p.uuid)}
                      aria-label={`${p.name}. Click to select`}
                    >
                      <Form.CardContent>
                        <ProviderDisplay
                          provider={p}
                          isSelected={false}
                          templateInfo={templateMap.get(p.template ?? "")}
                        />
                      </Form.CardContent>
                    </Form.CardButton>
                  ))
                )}
              </Stack>
            </Stack>
          ) : (
            /* Step 2 — the same drawer shows the selection + configuration. */
            <Stack spacing={3}>
              <Form.Section>
                <Form.Subheader>LLM Service Provider</Form.Subheader>
                <Form.CardButton
                  onClick={() => selectProvider(null)}
                  selected
                  aria-label={`Selected: ${selected.name}. Click to change.`}
                  sx={{ position: "relative" }}
                >
                  <Tooltip title="Change provider" placement="top" arrow>
                    <Box
                      sx={{
                        position: "absolute",
                        top: 8,
                        right: 8,
                        display: "inline-flex",
                        color: "text.secondary",
                      }}
                    >
                      <Edit size={16} />
                    </Box>
                  </Tooltip>
                  <Form.CardContent>
                    <ProviderDisplay
                      provider={selected}
                      isSelected={false}
                      hideCheckbox
                      templateInfo={templateMap.get(selected.template ?? "")}
                    />
                  </Form.CardContent>
                </Form.CardButton>
              </Form.Section>

              {environmentsError ? (
                <Alert severity="error" icon={<AlertTriangle size={18} />}>
                  Could not load the environments, so the provider&apos;s deployments
                  can&apos;t be checked. Reload the page to try again.
                </Alert>
              ) : targetEnvs.length === 0 && (
                <Alert severity="warning">
                  This provider isn&apos;t deployed yet. Deploy it from the organization
                  LLM providers page, or choose another provider.
                </Alert>
              )}

              {targetEnvs.length > 0 && (
                <RoutingSection
                  orgId={orgId}
                  primary={selected}
                  candidates={routingCandidates}
                  templateNames={(template) => templateMap.get(template ?? "")?.displayName}
                  value={routing}
                  onChange={setRouting}
                  disabled={createConfig.isPending}
                />
              )}

              <PolicyListSection
                providerId={selected.uuid}
                title="Guardrails"
                description="Add safety policies to enforce consistent protections on this configuration."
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
                onAdd={(g) =>
                  setGuardrails((prev) =>
                    prev.some((x) => x.name === g.name && x.version === g.version)
                      ? prev
                      : [...prev, g],
                  )
                }
                onEdit={(g) =>
                  setGuardrails((prev) =>
                    prev.map((x) => (x.name === g.name && x.version === g.version ? g : x)),
                  )
                }
                onRemove={(name, version) =>
                  setGuardrails((prev) =>
                    prev.filter((x) => !(x.name === name && x.version === version)),
                  )
                }
              />

              <ConfigNameSection
                value={configName}
                onChange={setConfigName}
                editable={configNameEditable}
                onEdit={() => setConfigNameEditable(true)}
                placeholder="my-llm-configuration"
              />

              {!isExternal && (
                <Form.Section>
                  <Form.Subheader>Environment Variable Names</Form.Subheader>
                  <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                    The platform injects the URL and API key into your agent at runtime under
                    these names. Edit only if your code uses different names.
                  </Typography>
                  <ListingTable.Container>
                    <ListingTable density="compact">
                      <ListingTable.Head>
                        <ListingTable.Row>
                          <ListingTable.Cell>
                            Variable Name{" "}
                            <Typography component="span" variant="caption" color="text.secondary">
                              (editable)
                            </Typography>
                          </ListingTable.Cell>
                          <ListingTable.Cell>Description</ListingTable.Cell>
                        </ListingTable.Row>
                      </ListingTable.Head>
                      <ListingTable.Body>
                        {ENV_VAR_KEYS.map((key) => (
                          <ListingTable.Row key={key}>
                            <ListingTable.Cell>
                              <TextInput
                                maxLength={INPUT_LIMITS.KEY}
                                value={envVarNames[key] ?? ""}
                                onChange={(event) => {
                                  envVarNamesEditedRef.current = true;
                                  setEnvVarNames((prev) => ({
                                    ...prev,
                                    [key]: event.target.value,
                                  }));
                                }}
                                copyable
                                copyTooltipText={`Copy ${envVarNames[key] || key}`}
                                size="small"
                              />
                            </ListingTable.Cell>
                            <ListingTable.Cell>
                              <Typography variant="body2" color="text.secondary">
                                {ENV_VAR_DESCRIPTIONS[key]}
                              </Typography>
                            </ListingTable.Cell>
                          </ListingTable.Row>
                        ))}
                      </ListingTable.Body>
                    </ListingTable>
                  </ListingTable.Container>
                </Form.Section>
              )}
            </Stack>
          )}

          <Box sx={{ display: "flex", gap: 1, justifyContent: "flex-start" }}>
            <Button variant="outlined" onClick={dismiss} disabled={createConfig.isPending}>
              Cancel
            </Button>
            <Button variant="contained" onClick={handleSave} disabled={!canSave}>
              {createConfig.isPending ? "Saving..." : "Save"}
            </Button>
          </Box>
        </Stack>
      </DrawerContent>
    </DrawerWrapper>
  );
}

export default AddLLMConfigPanel;
