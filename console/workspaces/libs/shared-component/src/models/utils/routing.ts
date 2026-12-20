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
  ModelRoutingPolicyName,
  ModelSpec,
  ModelTarget,
} from "@agent-management-platform/types";

/** The version a Model names the routers the gateways ship by; their v0 takes other params. */
export const BUILT_IN_ROUTER_VERSION = "v1";

/** The routers the gateway ships at v1, whose params the form builds from its targets. */
export const ROUTERS: ReadonlyArray<{ name: ModelRoutingPolicyName; label: string }> = [
  { name: "model-round-robin", label: "Round robin" },
  { name: "model-weighted-round-robin", label: "Weighted round robin" },
];

export const WEIGHTED_ROUTER: ModelRoutingPolicyName = "model-weighted-round-robin";
/** The router a Model gets by default: each target in turn. */
export const ROUND_ROBIN_ROUTER: ModelRoutingPolicyName = "model-round-robin";

/** True for a router the gateways ship, whose params come from the targets and their weights. */
export function isBuiltInRouter(name: string | undefined): boolean {
  return ROUTERS.some((r) => r.name === name);
}

/** The name routing params use for a target: its alias, else its model name. */
export function targetRef(target: Pick<ModelTarget, "alias" | "name">): string {
  return target.alias?.trim() || target.name.trim();
}

export function routerLabel(name: string | undefined): string {
  return ROUTERS.find((r) => r.name === name)?.label ?? name ?? "";
}

/** "Single target" without routing, else the router's label. */
export function routingLabel(spec: Pick<ModelSpec, "routing" | "targets">): string {
  if (!spec.routing) return spec.targets.length > 1 ? "Default target only" : "Single target";
  return routerLabel(spec.routing.policy.name);
}

/** Each weight's share of the total, in whole percent; all zero when nothing is weighted. */
export function weightShares(weights: number[]): number[] {
  const clean = weights.map((w) => (Number.isFinite(w) && w > 0 ? w : 0));
  const total = clean.reduce((sum, w) => sum + w, 0);
  if (!total) return clean.map(() => 0);
  return clean.map((w) => Math.round((w / total) * 100));
}

/** A target's weight in a weighted router's params, if any. */
export function targetWeight(
  spec: Pick<ModelSpec, "routing">,
  target: Pick<ModelTarget, "alias" | "name">,
): number | undefined {
  if (spec.routing?.policy.name !== WEIGHTED_ROUTER) return undefined;
  const ref = targetRef(target);
  const entry = spec.routing.params?.models?.find((m) => m.model === ref);
  return typeof entry?.weight === "number" ? entry.weight : undefined;
}
