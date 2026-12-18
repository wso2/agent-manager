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

import type {
  CatalogLLMProviderEntry,
  LLMRoutingConfig,
  LLMRoutingTarget,
} from "@agent-management-platform/types";

/** The most targets a routing takes, as the service allows. */
export const MAX_ROUTING_TARGETS = 20;

/** The largest weight a weighted target takes, as the service allows. */
export const MAX_ROUTING_WEIGHT = 1000;

/** Seconds a failed target is skipped unless the user sets otherwise; the gateway's default. */
export const DEFAULT_SUSPEND_DURATION = 30;

// Templates whose providers speak their own API: the gateway reaches them through a
// transformer, so they can be routed to but cannot be the primary the agent calls with
// the OpenAI API.
const TRANSLATED_TEMPLATES = new Set(["anthropic", "awsbedrock", "gemini", "mistralai"]);

// Templates that cannot take part in routing at all: Azure OpenAI's transformer needs an
// API version a provider does not record.
const UNSUPPORTED_TEMPLATES = new Set(["azure-openai"]);

/** Whether a provider of the template can be the primary of a routing. */
export function canBeRoutingPrimary(template?: string): boolean {
  const t = template ?? "";
  return !TRANSLATED_TEMPLATES.has(t) && !UNSUPPORTED_TEMPLATES.has(t);
}

/** Whether a provider of the template can be a routing target. */
export function canBeRoutingTarget(template?: string): boolean {
  return !UNSUPPORTED_TEMPLATES.has(template ?? "");
}

/** A routing request as the service takes it: weights only when weighted, and targets in order. */
export function routingForRequest(routing: LLMRoutingConfig): LLMRoutingConfig {
  const weighted = routing.strategy === "weighted";
  return {
    strategy: routing.strategy,
    suspendDuration: routing.suspendDuration,
    targets: routing.targets.map((t) => ({
      providerName: t.providerName,
      model: t.model.trim(),
      ...(weighted ? { weight: t.weight ?? 1 } : {}),
    })),
  };
}

/** Why the routing cannot be saved, or undefined when it can. */
export function routingProblem(routing: LLMRoutingConfig): string | undefined {
  if (routing.targets.length === 0) return "Add at least one target.";
  if (routing.targets.length > MAX_ROUTING_TARGETS) {
    return `Routing takes at most ${MAX_ROUTING_TARGETS} targets.`;
  }
  const seen = new Set<string>();
  for (const t of routing.targets) {
    if (!t.providerName) return "Choose a provider for every target.";
    if (!t.model.trim()) return "Enter a model for every target.";
    const weight = t.weight ?? 1;
    if (
      routing.strategy === "weighted" &&
      (!Number.isInteger(weight) || weight < 1 || weight > MAX_ROUTING_WEIGHT)
    ) {
      return `Every weight must be a whole number from 1 to ${MAX_ROUTING_WEIGHT}.`;
    }
    const key = `${t.providerName}\u0000${t.model.trim()}`;
    if (seen.has(key)) return `Model ${t.model.trim()} of ${t.providerName} is listed twice.`;
    seen.add(key);
  }
  const d = routing.suspendDuration;
  if (d !== undefined && (!Number.isInteger(d) || d < 0 || d > 86400)) {
    return "Suspend duration must be between 0 and 86400 seconds.";
  }
  return undefined;
}

/** The share of requests each target gets, as whole percentages in target order. */
export function routingShares(routing: LLMRoutingConfig): number[] {
  const weights = routing.targets.map((t: LLMRoutingTarget) =>
    routing.strategy === "weighted" ? Math.max(1, t.weight ?? 1) : 1,
  );
  const total = weights.reduce((a, b) => a + b, 0);
  return weights.map((w) => (total ? Math.round((w / total) * 100) : 0));
}

/** A model a provider serves in a routing, with its share of requests. */
export interface RoutedModel {
  model: string;
  share: number;
}

/**
 * The models each provider serves in a routing, by provider handle, in the order the providers
 * first appear among the targets.
 */
export function routedModelsByProvider(routing: LLMRoutingConfig): Map<string, RoutedModel[]> {
  const shares = routingShares(routing);
  const byProvider = new Map<string, RoutedModel[]>();
  routing.targets.forEach((t, i) => {
    const models = byProvider.get(t.providerName) ?? [];
    models.push({ model: t.model, share: shares[i] });
    byProvider.set(t.providerName, models);
  });
  return byProvider;
}

/**
 * The routing with providers replaced: each target of a provider swaps names (by handle) moves
 * to the provider it maps to, keeping its weight. It keeps its model too, unless clearModels
 * says the new provider serves other models (another template), when it is left to choose.
 */
export function swapRoutingProviders(
  routing: LLMRoutingConfig,
  swaps: Record<string, string>,
  clearModels = false,
): LLMRoutingConfig {
  if (Object.keys(swaps).length === 0) return routing;
  return {
    ...routing,
    targets: routing.targets.map((t) => {
      // Only swaps' own keys: a handle such as "constructor" must not find Object's.
      if (!Object.prototype.hasOwnProperty.call(swaps, t.providerName)) return t;
      const next = swaps[t.providerName];
      return { ...t, providerName: next, model: clearModels ? "" : t.model };
    }),
  };
}

/** Whether an edited routing differs from the saved one, as the service would store them. */
export function routingChanged(
  saved: LLMRoutingConfig | null | undefined,
  edited: LLMRoutingConfig | null | undefined,
): boolean {
  const norm = (r: LLMRoutingConfig | null | undefined) =>
    r ? JSON.stringify(routingForRequest(r)) : null;
  return norm(saved) !== norm(edited);
}

/**
 * The routing without a provider's targets, or null when none would be left (routing off).
 */
export function removeRoutingProvider(
  routing: LLMRoutingConfig,
  handle: string,
): LLMRoutingConfig | null {
  const targets = routing.targets.filter((t) => t.providerName !== handle);
  return targets.length ? { ...routing, targets } : null;
}

/**
 * The routing with a target on another provider, its model left to choose. With routing off it
 * starts round robin, with a target on the primary too so the primary keeps serving.
 */
export function addRoutingProvider(
  routing: LLMRoutingConfig | null,
  primaryHandle: string,
  handle: string,
): LLMRoutingConfig {
  const target = { providerName: handle, model: "", weight: 1 };
  if (!routing) {
    return {
      strategy: "roundRobin",
      suspendDuration: DEFAULT_SUSPEND_DURATION,
      targets: [{ providerName: primaryHandle, model: "", weight: 1 }, target],
    };
  }
  return { ...routing, targets: [...routing.targets, target] };
}

/** Matches a deployment's environment, which the catalog names by environment name or id. */
export type EnvironmentMatch = (environmentName?: string) => boolean;

/** The gateways provider is deployed on in the environment inEnv matches. */
export function gatewaysIn(
  provider: Pick<CatalogLLMProviderEntry, "deployments">,
  inEnv: EnvironmentMatch,
): Set<string> {
  return new Set(
    (provider.deployments ?? []).filter((d) => inEnv(d.environmentName)).map((d) => d.gatewayId),
  );
}

/**
 * Whether candidate can be a target of a routing whose primary is primary in the environment
 * inEnv matches: the proxy runs on a gateway that serves the primary there, and calls each
 * target through its route on that gateway.
 */
export function sharesGateway(
  primary: Pick<CatalogLLMProviderEntry, "deployments">,
  candidate: Pick<CatalogLLMProviderEntry, "deployments">,
  inEnv: EnvironmentMatch,
): boolean {
  const primaryGateways = gatewaysIn(primary, inEnv);
  return [...gatewaysIn(candidate, inEnv)].some((g) => primaryGateways.has(g));
}
