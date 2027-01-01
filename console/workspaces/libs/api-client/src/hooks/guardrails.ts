/**
 * Copyright (c) (2026-2027), Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { useAuthHooks } from "@agent-management-platform/auth";
import {
  type PolicyCatalogAvailabilityScope,
  type PolicyCatalogGatewayRef,
  type PolicyCatalogItem,
  type PolicyCatalogResponse,
  type PolicyCatalogSource,
  type PolicyCatalogStatus,
} from "@agent-management-platform/types";
import { listAvailableLLMPolicies } from "../apis";
import { useApiQuery } from "./react-query-notifications";

export interface GuardrailDefinition {
  name: string;
  version: string;
  displayName: string;
  description: string;
  provider: string;
  categories: string[];
  isLatest: boolean;
  /** Where the policy comes from: the public hub or an organization-managed custom policy. */
  source: PolicyCatalogSource;
  /** Whether the policy is installed on the gateways it would be deployed to. */
  status: PolicyCatalogStatus;
  /** Gateways the policy is missing on; set only when `status` is `not_installed`. */
  missingOn?: PolicyCatalogGatewayRef[];
  /**
   * Present only for installed policies (see useLLMPoliciesCatalog). When set,
   * PolicySelectorDrawer renders the parameter form directly from these.
   */
  parameters?: Record<string, unknown>;
  systemParameters?: Record<string, unknown>;
}

// Tier 1: Always hidden — infra/auth/MCP policies irrelevant to LLM governance,
// plus policies not available in the supported gateway version.
const NON_GUARDRAIL_POLICY_EXCLUDELIST = new Set([
  "api-key-auth",
  "basic-auth",
  "jwt-auth",
  "cors",
  // Rate limits: providers set these in the Rate Limiting tab, agents in their
  // own guardrail picker (see filterAgentGuardrailPolicies).
  "advanced-ratelimit",
  "basic-ratelimit",
  "token-based-ratelimit",
  "llm-cost-based-ratelimit",
  // Calculates the cost for llm-cost-based-ratelimit; the service adds it.
  "llm-cost",
  "mcp-acl-list",
  "mcp-auth",
  "mcp-authz",
  "mcp-rewrite",
  "mcp-ratelimit",
  "respond",
  "redirect",
  "semantic-tool-filtering",
  // Not available in gateway v1.0.0
  // Infra/mediation policies that only become visible once the picker reads the
  // full, unfiltered gateway manifest instead of the hub's categories=Guardrails,AI
  // filter (useLLMPoliciesCatalog) — none of these are LLM guardrails.
  "analytics-header-filter",
  "backend-jwt",
  "dynamic-endpoint",
  "host-rewrite",
  "json-xml-mediator",
  "log-message",
  // Found live against a real gateway manifest (2026-07-17): more mediation
  // policies not covered by the upstream build-manifest.yaml audit above.
  "remove-headers",
  "request-rewrite",
  "set-headers",
  "subscription-validation",
]);

// Rate limits that can be set on a single agent's LLM proxy.
const AGENT_RATE_LIMIT_POLICIES = new Set([
  "advanced-ratelimit",
  "basic-ratelimit",
  "token-based-ratelimit",
  "llm-cost-based-ratelimit",
]);

/**
 * Filters the raw policy catalog for display in the guardrail selector.
 *
 * Always hidden: infra/auth/MCP policies (NON_GUARDRAIL_POLICY_EXCLUDELIST).
 * Not-installed policies the hub categorises must be categorised "Guardrails"
 * to be shown; rows without categories (from the gateways) are exempt.
 * Everything else is shown, including guardrails that need external system
 * configuration on the gateway (AWS Bedrock, Azure Content Safety, …).
 */
export function filterGuardrailPolicies(
  policies: GuardrailDefinition[],
): GuardrailDefinition[] {
  return policies.filter((p) => {
    // The hub tags about twenty non-guardrail policies "AI"; a not-installed
    // policy the hub categorises is only worth offering when it files it under
    // Guardrails. Rows with no categories come from the gateways (custom
    // policies, or ones on only some gateways that the hub doesn't know), so the
    // rule doesn't apply to them; the exclude list still does.
    if (
      p.status === "not_installed" &&
      p.categories.length > 0 &&
      !p.categories.includes("Guardrails")
    )
      return false;
    return !NON_GUARDRAIL_POLICY_EXCLUDELIST.has(p.name);
  });
}

/**
 * The guardrails filterGuardrailPolicies shows, plus the rate limits. For an
 * agent's LLM configuration, whose policies run on that agent's own proxy.
 * The hub files rate limits under "AI", not "Guardrails", so they are kept
 * whatever their category or status.
 */
export function filterAgentGuardrailPolicies(
  policies: GuardrailDefinition[],
): GuardrailDefinition[] {
  const guardrails = new Set(filterGuardrailPolicies(policies));
  return policies.filter(
    (p) => guardrails.has(p) || AGENT_RATE_LIMIT_POLICIES.has(p.name),
  );
}

export interface GuardrailsCatalogResponse {
  count: number;
  data: GuardrailDefinition[];
  /** False when the policy hub is disabled or unreachable (installed policies still list). */
  hubAvailable: boolean;
  availabilityScope: PolicyCatalogAvailabilityScope;
  /**
   * False when no checked gateway has reported its policies yet: each row's
   * status is then "not known", not "missing", so no unavailable warnings.
   */
  availabilityKnown: boolean;
}

export function toGuardrailDefinition(
  item: PolicyCatalogItem,
): GuardrailDefinition {
  return {
    name: item.name,
    version: item.version,
    displayName: item.displayName || item.name,
    description: item.description ?? "",
    provider: item.source,
    source: item.source,
    status: item.status,
    missingOn: item.missingOn,
    categories: item.categories ?? [],
    isLatest: true,
    // Left undefined for not-installed items (no schema available). An inline,
    // possibly empty, object is what tells PolicySelectorDrawer the schema is known.
    parameters: item.parameters,
    systemParameters: item.systemParameters,
  };
}

/** Maps the agent-manager-service policy catalog response 1:1 for the picker. */
export function toGuardrailCatalog(
  resp: PolicyCatalogResponse,
): GuardrailsCatalogResponse {
  return {
    count: resp.count,
    data: (resp.list ?? []).map(toGuardrailDefinition),
    hubAvailable: resp.hubAvailable,
    availabilityScope: resp.availabilityScope,
    // Absent only from an older service; assume availability is known then.
    availabilityKnown: resp.availabilityKnown ?? true,
  };
}

/**
 * Fetches the merged LLM policy catalog from agent-manager-service: the public hub's
 * policies plus organization-managed custom ones, each flagged installed or
 * not-installed against the gateways the provider is deployed to (or all managed
 * gateways when no provider is given). The browser never calls the policy hub.
 */
export function useLLMPoliciesCatalog(
  orgName?: string,
  enabled = true,
  providerId?: string,
) {
  const { getToken } = useAuthHooks();

  return useApiQuery<GuardrailsCatalogResponse>({
    queryKey: ["LLM gateway policies catalog", orgName, providerId],
    enabled: enabled && Boolean(orgName),
    queryFn: async () => {
      if (!orgName) {
        throw new Error("Organization name is required to list LLM policies.");
      }
      const token = await getToken();
      const resp = await listAvailableLLMPolicies(
        { orgName },
        { providerId },
        async () => token,
      );
      return toGuardrailCatalog(resp);
    },
  });
}
