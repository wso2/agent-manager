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

import { useCallback, useMemo } from "react";
import { useNavigate } from "react-router-dom";
import {
  useGetAgent,
  useGetAgentCard,
  useListAllAgentMCPConfigs,
  useListAllAgentModelConfigs,
  useListCatalogLLMProviders,
  useListLLMProviderTemplates,
} from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { Alert, Skeleton, Stack } from "@wso2/oxygen-ui";
import { Cpu } from "@wso2/oxygen-ui-icons-react";
import {
  AgentMap,
  NESTED_CARD_SX,
  type AgentMapResource,
} from "@agent-management-platform/shared-component";
import type {
  AgentModelConfigListItem,
  ProviderConfig,
} from "@agent-management-platform/types";
import {
  buildConfigureTabHref,
  displayAgentSubType,
  displayProvisionTypes,
  isExternalAgent,
  servesA2A,
} from "@agent-management-platform/views";
import { summarizeAgentCard } from "./agentCardSummary";
import {
  buildAddLLMProviderHref,
  buildLLMProviderViewHref,
  buildMCPProxyViewHref,
} from "./configureTabLink";
import { getProviderAvatarColor } from "./providerAvatar";
import { useAgentSetupState } from "./useAgentSetupState";
import { ViewApiKeyButton } from "./ViewApiKeyButton";
import { modelBindingOf, modelViewHref } from "../ModelConfig/modelBinding";
import { useModelsAvailable } from "../hooks/useModelsAvailable";

interface EnvAgentMapProps {
  orgId: string;
  projectId: string;
  agentId: string;
  envId: string;
  external?: boolean;
}

// An MCP config's env mapping names its proxy in one of these, depending on when
// it was saved.
function getMCPProxyName(config?: ProviderConfig): string | undefined {
  return config?.proxyName
    ?? config?.proxyId
    ?? config?.mcpProxyName
    ?? config?.mcpProxyId
    ?? config?.providerName;
}

/**
 * What a config is bound to. An organization has a single environment ("default": the
 * server rewrites any environment a request names to it), and a list item carries its
 * binding as that environment's one mapping, so the binding is read without matching an
 * environment name. A config bound to nothing has no mapping and stays off the map.
 */
const bindingOf = (config: AgentModelConfigListItem) =>
  Object.values(config.envMappings ?? {})[0];

/** The configs that are bound to something. */
const bound = (configs: AgentModelConfigListItem[]) =>
  configs.filter((config) => !!bindingOf(config));

/**
 * The agent's overview, per environment, as a map (see AgentMap): the A2A interfaces and
 * skills from its agent card, and the LLM providers and MCP servers deployed to this
 * environment. Stays out of the way while the first-run checklist is showing.
 */
export function EnvAgentMap({ orgId, projectId, agentId, envId, external }: EnvAgentMapProps) {
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("agent");
  const { status } = useAgentSetupState(orgId, projectId, agentId, envId);
  const { data: agent } = useGetAgent({ orgName: orgId, projName: projectId, agentName: agentId });
  const isA2A = servesA2A(agent);
  const { data: cardData, isError: cardFailed } = useGetAgentCard(
    { orgName: orgId, projName: projectId, agentName: agentId, envId },
    { enabled: isA2A },
  );
  // Every config, every page: a binding for this environment can be anywhere in the list.
  const listParams = { orgName: orgId, projName: projectId, agentName: agentId };
  const { data: modelList, isError: modelsFailed } = useListAllAgentModelConfigs(listParams);
  const { data: mcpList, isError: mcpFailed } = useListAllAgentMCPConfigs(listParams);
  // Still loading: no data yet and no failure. Shown as loading, never as an empty list.
  const modelsLoading = !modelList && !modelsFailed;
  const mcpLoading = !mcpList && !mcpFailed;
  const cardLoading = isA2A && cardData === undefined && !cardFailed;
  // The provider's logo: the catalog entry (providerName is its handle) names a template,
  // whose metadata carries the logo, as on the LLM provider's own page. One request each,
  // shared by every provider.
  const { data: providerCatalog } = useListCatalogLLMProviders({ orgName: orgId }, { limit: 50 });
  const { data: templatesData } = useListLLMProviderTemplates({ orgName: orgId });
  const modelsAvailable = useModelsAvailable();

  // Built from the two config lists alone: each list document already says what the
  // config is bound to, so there is no request per config. LLM configurations split into
  // the LLM providers and the Models the agent calls, drawn as two groups.
  const llmConfigs = useMemo(() => bound(modelList?.configs ?? []), [modelList]);
  const gatewayModels = useMemo(
    () =>
      llmConfigs.flatMap((config): AgentMapResource[] => {
        const model = modelBindingOf(config);
        if (!model) return [];
        // A Model binding opens the Model's page (when the caller can see Models).
        const href = modelsAvailable
          ? modelViewHref(orgId, model.modelName)
          : buildLLMProviderViewHref(orgId, projectId, agentId, config.uuid);
        return [{
          id: config.uuid,
          name: config.name,
          // The group already says Model: the Model's identifier and the endpoint.
          subtitle: `${model.modelName} · ${model.endpointName}`,
          avatarIcon: <Cpu size={28} />,
          onClick: () => navigate(href),
        }];
      }),
    [llmConfigs, orgId, projectId, agentId, navigate, modelsAvailable],
  );
  const models = useMemo(
    () =>
      llmConfigs.filter((config) => !modelBindingOf(config)).map((config): AgentMapResource => {
        const providerName = bindingOf(config)?.configuration?.providerName;
        const entry = providerCatalog?.entries.find((e) => e.handle === providerName);
        const template = templatesData?.templates.find((t) => t.id === entry?.template);
        const href = buildLLMProviderViewHref(orgId, projectId, agentId, config.uuid);
        return {
          id: config.uuid,
          name: config.name,
          subtitle: template?.name ?? providerName,
          avatarSrc: template?.metadata?.logoUrl,
          avatarColor: getProviderAvatarColor(providerName ?? config.name),
          onClick: () => navigate(href),
        };
      }),
    [llmConfigs, providerCatalog, templatesData, orgId, projectId, agentId, navigate],
  );
  const mcpServers = useMemo(
    () =>
      bound(mcpList?.configs ?? []).map((config): AgentMapResource => {
        const href = buildMCPProxyViewHref(orgId, projectId, agentId, config.uuid);
        return {
          id: config.uuid,
          name: config.name,
          // The MCP server it binds to. MCP servers have no logo: a plain initial.
          subtitle: getMCPProxyName(bindingOf(config)?.configuration),
          onClick: () => navigate(href),
        };
      }),
    [mcpList, orgId, projectId, agentId, navigate],
  );

  const card = useMemo(() => summarizeAgentCard(cardData?.card), [cardData]);
  const interfaces = useMemo(
    () => card.interfaces.map(({ url, binding }) => ({ url, binding })),
    [card],
  );
  const skills = useMemo(() => card.skillNames.map((name) => ({ name })), [card]);
  const mapAgent = useMemo(() => {
    const provisioning = agent?.provisioning?.type;
    const kind = provisioning ? displayProvisionTypes(provisioning) : undefined;
    const subType = isExternalAgent(agent) && isA2A
      ? "A2A"
      : displayAgentSubType(agent?.agentType?.subType);
    return {
      name: agent?.displayName ?? agentId,
      subtitle: [kind, subType].filter(Boolean).join(" · ") || undefined,
    };
  }, [agent, agentId, isA2A]);

  // Each group's Add opens the LLM configuration form with its kind already chosen.
  const onAddModel = useCallback(
    () => navigate(buildAddLLMProviderHref(orgId, projectId, agentId,
      modelsAvailable ? "provider" : undefined)),
    [navigate, orgId, projectId, agentId, modelsAvailable],
  );
  const onAddGatewayModel = useCallback(
    () => navigate(buildAddLLMProviderHref(orgId, projectId, agentId, "model")),
    [navigate, orgId, projectId, agentId],
  );
  const onAddMcpServer = useCallback(
    () => navigate(buildConfigureTabHref(orgId, projectId, agentId, "tools")),
    [navigate, orgId, projectId, agentId],
  );
  const onAddInterface = useCallback(
    () => navigate(buildConfigureTabHref(orgId, projectId, agentId, "a2a", envId)),
    [navigate, orgId, projectId, agentId, envId],
  );

  if (status !== "done") {
    return null;
  }
  // An A2A agent can add an interface from the map: in the interfaces' place while it has no
  // card yet (registering one), else below them.
  // Only once the card is known: registering is for an agent with no card yet.
  const canAddInterface = canWrite && isA2A && !cardLoading && !cardFailed;

  // A list that failed to load is not an empty one: say so, and offer no Add for it, so
  // nobody creates a duplicate of a config the map couldn't show.
  const failed = [
    isA2A && cardFailed && "agent card",
    modelsFailed && "LLM configurations",
    mcpFailed && "MCP servers",
  ].filter(Boolean);

  if (modelsLoading || mcpLoading || cardLoading) {
    return <Skeleton variant="rounded" height={720} aria-label="Loading the agent map" />;
  }

  return (
    <Stack spacing={2}>
      {failed.length > 0 && (
        <Alert severity="error" variant="outlined">
          Unable to load the agent&apos;s {failed.join(" and ")}. Try again later.
        </Alert>
      )}
      <AgentMap
        agent={mapAgent}
        interfaces={interfaces}
        skills={skills}
        models={models}
        // The Models group shows where Models are available, or once the agent binds one.
        gatewayModels={modelsAvailable || gatewayModels.length > 0 ? gatewayModels : undefined}
        mcpServers={mcpServers}
        onAddModel={canWrite && !modelsFailed ? onAddModel : undefined}
        onAddGatewayModel={
          canWrite && !modelsFailed && modelsAvailable ? onAddGatewayModel : undefined
        }
        onAddMcpServer={canWrite && !mcpFailed ? onAddMcpServer : undefined}
        onAddInterface={canAddInterface ? onAddInterface : undefined}
        actions={external ? <ViewApiKeyButton variant="outlined" /> : undefined}
        sx={NESTED_CARD_SX}
      />
    </Stack>
  );
}
