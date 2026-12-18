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

import { useAuthHooks } from "@agent-management-platform/auth";
import {
  type PolicyCatalogAvailabilityScope,
  type PolicyCatalogGatewayRef,
  type PolicyCatalogItem,
  type PolicyCatalogResponse,
  type PolicyCatalogSource,
  type PolicyCatalogStatus,
} from "@agent-management-platform/types";
import { listAvailableLLMPolicies } from "../apis/llm-provider-gateway";
import { useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";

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

// Gateway policies that are not guardrails (auth, CORS, rate limiting, routing,
// transformers, MCP-only) never reach the console: agent-manager-service leaves
// them out of GET /llm-providers/policies (gwsvc.IsGuardrailPolicy), the
// catalog every guardrail picker reads.

/**
 * Filters the policy catalog for display in the guardrail selector. The
 * service has already left out policies that are not guardrails.
 *
 * Not-installed hub policies the hub categorises must be categorised
 * "Guardrails" to be shown; custom policies and rows without categories (from
 * the gateways) are exempt.
 * Everything else is shown, including guardrails that need external system
 * configuration on the gateway (AWS Bedrock, Azure Content Safety, …).
 */
export function filterGuardrailPolicies(
  policies: GuardrailDefinition[],
): GuardrailDefinition[] {
  // The hub tags about twenty non-guardrail policies "AI"; a not-installed
  // hub policy is only worth offering when the hub files it under Guardrails.
  // Custom policies are exempt even when they share a name with a hub entry
  // and carry its categories, and so are rows with no categories (ones on
  // only some gateways that the hub doesn't know).
  return policies.filter(
    (p) =>
      !(
        p.source === "hub" &&
        p.status === "not_installed" &&
        p.categories.length > 0 &&
        !p.categories.includes("Guardrails")
      ),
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
  return usePoliciesCatalog(orgName, enabled, { providerId });
}

/**
 * The policies a Model takes: the guardrails plus the Model rate limits (token-based and
 * request limits), which the guardrail catalog leaves out.
 */
export function useModelPoliciesCatalog(orgName?: string, enabled = true) {
  return usePoliciesCatalog(orgName, enabled, { for: "model" });
}

/**
 * The policies a Model routes its requests with: those filed under the Routing category, plus
 * the Model routers the gateways ship. Every row carries the Routing category.
 */
export function useModelRoutingPoliciesCatalog(orgName?: string, enabled = true) {
  return usePoliciesCatalog(orgName, enabled, { for: "routing" });
}

/** The policy catalog category of routing policies. */
export const ROUTING_POLICY_CATEGORY = "Routing";

/** The rows of a catalog filed under the Routing category. */
export function filterRoutingPolicies(
  policies: GuardrailDefinition[],
): GuardrailDefinition[] {
  return policies.filter((p) => p.categories.includes(ROUTING_POLICY_CATEGORY));
}

function usePoliciesCatalog(
  orgName: string | undefined,
  enabled: boolean,
  query: { providerId?: string; for?: "model" | "routing" },
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const { getToken } = useAuthHooks();

  return useApiQuery<GuardrailsCatalogResponse>({
    queryKey: [
      "LLM gateway policies catalog",
      orgName,
      query.providerId,
      // Only the Model and routing catalogs add an element, so the guardrail catalog keeps its key.
      ...(query.for ? [query.for] : []),
    ],
    enabled: gatewayPresent && enabled && Boolean(orgName),
    queryFn: async () => {
      if (!orgName) {
        throw new Error("Organization name is required to list LLM policies.");
      }
      const token = await getToken();
      const resp = await listAvailableLLMPolicies(
        { orgName },
        query,
        async () => token,
      );
      return toGuardrailCatalog(resp);
    },
  });
}
