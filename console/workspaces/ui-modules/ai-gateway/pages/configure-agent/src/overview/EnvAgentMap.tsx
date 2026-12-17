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
  useListIdentityProviders,
} from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { Alert, Stack } from "@wso2/oxygen-ui";
import {
  AgentMap,
  AgentMapSkeleton,
  NESTED_CARD_SX,
  useAgentOverviewActions,
  useAgentSetupState,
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
import { buildLLMProviderViewHref, buildMCPProxyViewHref } from "./configureTabLink";
import { getProviderAvatarColor } from "./providerAvatar";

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

// Shorter than the map's own default, so it lines up with the Evaluations and Traces
// card beside it on the overview.
const MAP_HEIGHT = 440;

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
  // Buttons other modules add, such as observability's "Configure instrumentation".
  const actions = useAgentOverviewActions({
    orgId, projectId, agentId, envId, external, variant: "outlined",
  });
  const { data: agent } = useGetAgent({ orgName: orgId, projName: projectId, agentName: agentId });
  const { data: identityProviders } = useListIdentityProviders(
    { orgName: orgId },
    { enabled: !!agent?.identity, silent: true },
  );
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

  // Built from the two config lists alone: each list document already says what the
  // config is bound to, so there is no request per config.
  const models = useMemo(
    () =>
      bound(modelList?.configs ?? []).map((config): AgentMapResource => {
        const binding = bindingOf(config)?.configuration;
        const providerName = binding?.providerName;
        const entry = providerCatalog?.entries.find((e) => e.handle === providerName);
        const template = templatesData?.templates.find((t) => t.id === entry?.template);
        const href = buildLLMProviderViewHref(orgId, projectId, agentId, config.uuid);
        // A routed config spreads requests across several providers: the main one and every
        // provider its targets name.
        const routed = binding?.routing
          ? Array.from(
            new Set([
              ...(providerName ? [providerName] : []),
              ...binding.routing.targets.map((t) => t.providerName),
            ]),
          )
          : [];
        const avatarOf = (handle: string) => {
          const e = providerCatalog?.entries.find((p) => p.handle === handle);
          const t = templatesData?.templates.find((tpl) => tpl.id === e?.template);
          return {
            name: e?.name ?? handle,
            avatarSrc: t?.metadata?.logoUrl,
            avatarColor: getProviderAvatarColor(handle),
          };
        };
        const routedAvatars = routed.length > 1 ? routed.map(avatarOf) : [];
        return {
          id: config.uuid,
          name: config.name,
          // A routed config names the providers it routes to; others, their type.
          subtitle: routedAvatars.length
            ? routedAvatars.map((a) => a.name).join(", ")
            : template?.name ?? providerName,
          avatarSrc: template?.metadata?.logoUrl,
          avatarColor: getProviderAvatarColor(providerName ?? config.name),
          ...(routedAvatars.length ? { avatars: routedAvatars } : {}),
          onClick: () => navigate(href),
        };
      }),
    [modelList, providerCatalog, templatesData, orgId, projectId, agentId, navigate],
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
    const issuer = agent?.identity?.issuer;
    const providerName = issuer
      ? identityProviders?.list.find((provider) => provider.issuer === issuer)?.displayName
        ?? issuer
      : undefined;
    return {
      name: agent?.displayName ?? agentId,
      subtitle: [kind, subType].filter(Boolean).join(" · ") || undefined,
      ...(providerName ? { identityProviderName: providerName } : {}),
    };
  }, [agent, agentId, identityProviders, isA2A]);

  const onAddModel = useCallback(
    () => navigate(buildConfigureTabHref(orgId, projectId, agentId, "llm")),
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

  // While the setup state is still being worked out, the page would otherwise show an empty
  // card: show the map's shape instead. Once it settles, either the setup checklist shows
  // ("needed", and this panel steps aside) or the map does.
  if (status === "loading") {
    return <AgentMapSkeleton height={MAP_HEIGHT} sx={NESTED_CARD_SX} />;
  }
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
    modelsFailed && "LLM providers",
    mcpFailed && "MCP servers",
  ].filter(Boolean);

  if (modelsLoading || mcpLoading || cardLoading) {
    return <AgentMapSkeleton height={MAP_HEIGHT} sx={NESTED_CARD_SX} />;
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
        mcpServers={mcpServers}
        onAddModel={canWrite && !modelsFailed ? onAddModel : undefined}
        onAddMcpServer={canWrite && !mcpFailed ? onAddMcpServer : undefined}
        onAddInterface={canAddInterface ? onAddInterface : undefined}
        actions={actions ?? undefined}
        height={MAP_HEIGHT}
        sx={NESTED_CARD_SX}
      />
    </Stack>
  );
}
