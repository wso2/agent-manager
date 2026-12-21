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

import { useMemo } from "react";
import { useLLMPoliciesCatalog } from "@agent-management-platform/api-client";
import type { PolicySelection as GuardrailSelection } from "@agent-management-platform/shared-component";
import type {
  CatalogLLMProviderEntry,
  Environment,
  LLMProviderTemplateListResponse,
  LLMRoutingConfig,
  ListCatalogLLMProvidersResponse,
  ProviderConfig,
} from "@agent-management-platform/types";
import { canBeRoutingTarget, sharesGateway } from "../utils/routing";

export interface LLMProviderOptionsInput {
  orgId: string | undefined;
  catalogData: ListCatalogLLMProvidersResponse | undefined;
  templatesData: LLMProviderTemplateListResponse | undefined;
  environments: Environment[];
  selectedEnvIndex: number;
  selectedEnvName: string;
  /** The saved provider configuration of the selected environment. */
  providerConfig: ProviderConfig | undefined;
  pendingProviderByEnv: Record<string, string>;
  routingByEnv: Record<string, LLMRoutingConfig | null>;
  guardrailsByEnv: Record<string, GuardrailSelection[]>;
  /** The handle of the routed provider whose card's change drawer is open. */
  routedDrawerFor: string | null;
}

/**
 * What the page derives for the selected environment from the catalog, the templates and the
 * draft: the provider shown and the ones it can be changed to, the routing as it will be saved
 * and the providers it can use, and the guardrails with their display names.
 */
export function useLLMProviderOptions({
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
}: LLMProviderOptionsInput) {
  const catalogProvider = useMemo(() => {
    if (!providerConfig?.providerName || !catalogData?.entries)
      return undefined;
    return catalogData.entries.find(
      (e) => e.handle === providerConfig.providerName,
    );
  }, [providerConfig?.providerName, catalogData]);

  // The provider whose guardrail catalog should be shown for the selected env:
  // a not-yet-saved pending selection takes priority over the previously saved
  // one. providerConfig.providerUuid is the saved mapping's own UUID — more
  // direct than re-resolving it via a catalog name/handle lookup.
  const selectedProviderUuid = useMemo(() => {
    const pendingUuid = pendingProviderByEnv[selectedEnvName];
    return pendingUuid ?? providerConfig?.providerUuid ?? catalogProvider?.uuid;
  }, [pendingProviderByEnv, selectedEnvName, providerConfig?.providerUuid, catalogProvider]);

  // The routing as it will be saved: this session's edit, else the stored one.
  const effectiveRouting = useMemo(
    () =>
      selectedEnvName in routingByEnv
        ? routingByEnv[selectedEnvName]
        : (providerConfig?.routing ?? null),
    [providerConfig?.routing, routingByEnv, selectedEnvName],
  );

  // The routing's primary (the provider the agent calls, as it will be saved) and the providers
  // its targets may name: those deployed in this environment, whose gateway the proxy runs on.
  const routingPrimary = useMemo(() => {
    const pendingUuid = pendingProviderByEnv[selectedEnvName];
    return pendingUuid
      ? catalogData?.entries?.find((e) => e.uuid === pendingUuid)
      : catalogProvider;
  }, [pendingProviderByEnv, selectedEnvName, catalogData, catalogProvider]);
  const routingCandidates = useMemo(() => {
    const env = environments[selectedEnvIndex];
    const inEnv = (name?: string) => name === env?.name || (!!env?.id && name === env.id);
    return (catalogData?.entries ?? []).filter(
      (e) =>
        (e.deployments ?? []).some((d) => inEnv(d.environmentName)) &&
        (!routingPrimary || sharesGateway(routingPrimary, e, inEnv)),
    );
  }, [catalogData, environments, selectedEnvIndex, routingPrimary]);

  // The providers a routed provider can be replaced with: any provider a routing can target that
  // is deployed in this environment (whose gateway the proxy runs on), the main one included,
  // but not another provider the routing already uses.
  const routedSwapCandidates = useMemo(() => {
    if (!routedDrawerFor || !effectiveRouting) return [];
    const entries = catalogData?.entries ?? [];
    const primaryHandle = pendingProviderByEnv[selectedEnvName]
      ? entries.find((e) => e.uuid === pendingProviderByEnv[selectedEnvName])?.handle
      : providerConfig?.providerName;
    const otherRouted = new Set(
      effectiveRouting.targets
        .map((t) => t.providerName)
        .filter((handle) => handle !== routedDrawerFor && handle !== primaryHandle),
    );
    return routingCandidates
      .filter((e) => canBeRoutingTarget(e.template))
      .filter((e) => !otherRouted.has(e.handle))
      .map((e) => ({
        uuid: e.uuid,
        id: e.handle,
        name: e.name,
        template: e.template,
        version: e.version,
        deployments: e.deployments,
        security: e.security,
        rateLimiting: e.rateLimiting,
        policies: e.policies,
      }));
  }, [
    routedDrawerFor,
    effectiveRouting,
    catalogData,
    selectedEnvName,
    routingCandidates,
    pendingProviderByEnv,
    providerConfig?.providerName,
  ]);

  // The providers the routing can add: those it can target in this environment that it does not
  // use yet, the main one aside.
  const addProviderCandidates = useMemo(() => {
    const inUse = new Set([
      ...(effectiveRouting?.targets.map((t) => t.providerName) ?? []),
      routingPrimary?.handle,
    ]);
    return routingCandidates
      .filter((e) => canBeRoutingTarget(e.template) && !inUse.has(e.handle))
      .map((e) => ({
        uuid: e.uuid,
        id: e.handle,
        name: e.name,
        template: e.template,
        version: e.version,
        deployments: e.deployments,
        security: e.security,
        rateLimiting: e.rateLimiting,
        policies: e.policies,
      }));
  }, [effectiveRouting, routingPrimary, routingCandidates]);

  // Friendly-name lookup for guardrails. Same gateway-manifest + hub-enriched
  // catalog the picker uses (react-query dedupes this with the drawer's own
  // fetch), consulted only to label already-saved guardrails — which persist as
  // name/version/params and so carry no displayName of their own.
  const { data: guardrailCatalog } = useLLMPoliciesCatalog(
    orgId,
    true,
    selectedProviderUuid,
  );
  const guardrailDisplayNames = useMemo(() => {
    const names = new Map<string, string>();
    for (const policy of guardrailCatalog?.data ?? []) {
      if (policy.displayName) names.set(policy.name, policy.displayName);
    }
    return names;
  }, [guardrailCatalog]);

  const templateMap = useMemo(() => {
    const map = new Map<string, { displayName: string; logoUrl?: string }>();
    for (const t of templatesData?.templates ?? []) {
      map.set(t.name, { displayName: t.name, logoUrl: t.metadata?.logoUrl });
      map.set(t.id, { displayName: t.name, logoUrl: t.metadata?.logoUrl });
    }
    return map;
  }, [templatesData]);

  const providers = useMemo(
    () =>
      (catalogData?.entries ?? []).map((e) => ({
        uuid: e.uuid,
        id: e.handle,
        name: e.name,
        template: e.template,
        version: e.version,
        deployments: e.deployments,
        security: e.security,
        rateLimiting: e.rateLimiting,
        policies: e.policies,
      })),
    [catalogData],
  );

  // Guardrails configured on the LLM provider itself (org level), shown
  // read-only alongside the per-agent-config guardrails edited below. When the
  // user has picked a new (not-yet-saved) provider for this env, show that
  // provider's own guardrails instead of the previously saved one's.
  const orgGuardrails = useMemo(() => {
    const pendingUuid = pendingProviderByEnv[selectedEnvName];
    const pendingCatalogProvider = pendingUuid
      ? catalogData?.entries?.find((e: CatalogLLMProviderEntry) => e.uuid === pendingUuid)
      : undefined;

    const seen = new Set<string>();
    const list: { key: string; label: string }[] = [];

    if (pendingCatalogProvider) {
      for (const name of pendingCatalogProvider.policies ?? []) {
        if (seen.has(name)) continue;
        seen.add(name);
        list.push({ key: name, label: guardrailDisplayNames.get(name) ?? name });
      }
      return list;
    }

    for (const policy of providerConfig?.providerPolicies ?? []) {
      const key = `${policy.name}@${policy.version}`;
      if (seen.has(key)) continue;
      seen.add(key);
      list.push({ key, label: guardrailDisplayNames.get(policy.name) ?? policy.name });
    }
    return list;
  }, [providerConfig, guardrailDisplayNames, pendingProviderByEnv, selectedEnvName, catalogData]);

  const templateLogo = useMemo(() => {
    if (!catalogProvider?.template || !templatesData?.templates)
      return undefined;
    const tpl = templatesData.templates.find(
      (t) => t.id === catalogProvider.template,
    );
    return tpl?.metadata?.logoUrl;
  }, [catalogProvider, templatesData]);

  const templateDisplayName = useMemo(() => {
    if (!catalogProvider?.template || !templatesData?.templates)
      return undefined;
    const tpl = templatesData.templates.find(
      (t) => t.id === catalogProvider.template,
    );
    return tpl?.name;
  }, [catalogProvider, templatesData]);

  const guardrails = useMemo(
    () =>
      (guardrailsByEnv[selectedEnvName] ?? []).map((g) => ({
        ...g,
        // Resolve the label at render time (never persisted): guardrails added
        // this session already carry the drawer's displayName; ones loaded from
        // the saved config don't, so fall back to the catalog lookup, then name.
        displayName:
          g.displayName ?? guardrailDisplayNames.get(g.name) ?? g.name,
      })),
    [guardrailsByEnv, selectedEnvName, guardrailDisplayNames],
  );

  return {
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
  };
}

export type LLMProviderOptions = ReturnType<typeof useLLMProviderOptions>;
