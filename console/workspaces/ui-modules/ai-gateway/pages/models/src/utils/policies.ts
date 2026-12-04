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

// Converts between the shared policy picker's selections and the gateway
// policies a Model or endpoint carries ({name, version: "v1", params}).

import {
  filterGuardrailPolicies,
  type GuardrailDefinition,
} from "@agent-management-platform/api-client";
import type { PolicySelection } from "@agent-management-platform/shared-component";
import { globalConfig, type GatewayPolicy } from "@agent-management-platform/types";

/** "v1.2.3", "1.2.3" or "v1-beta" → "v1": the gateway kinds name a policy's major version. */
export function majorVersion(version: string): string {
  const bare = version.trim().replace(/^v/i, "");
  const major = bare.split(/[.-]/)[0]?.trim();
  return `v${major || "1"}`;
}

export function policyFromSelection(selection: PolicySelection): GatewayPolicy {
  const params = selection.settings;
  return {
    name: selection.name,
    version: majorVersion(selection.version),
    ...(params && Object.keys(params).length ? { params } : {}),
  };
}

export function selectionFromPolicy(policy: GatewayPolicy): PolicySelection {
  return { name: policy.name, version: policy.version, settings: policy.params };
}

/**
 * Adds the selection, or replaces the entry with the same name and major version
 * (a saved policy says "v1"; the picker hands back the gateway's full version).
 */
export function upsertSelection(
  list: PolicySelection[],
  next: PolicySelection,
): PolicySelection[] {
  const i = list.findIndex(
    (p) => p.name === next.name && majorVersion(p.version) === majorVersion(next.version),
  );
  if (i < 0) return [...list, next];
  const copy = [...list];
  copy[i] = next;
  return copy;
}

export function removeSelection(
  list: PolicySelection[],
  name: string,
  version: string,
): PolicySelection[] {
  return list.filter(
    (p) => p.name !== name || majorVersion(p.version) !== majorVersion(version),
  );
}

/**
 * Rate limits offered on a Model. llm-cost-based-ratelimit is left out: it needs
 * the llm-cost policy, which amp-api adds for providers but not for Models.
 */
export const MODEL_RATE_LIMIT_POLICIES: Record<string, string> = {
  "token-based-ratelimit": "Token-based rate limit",
  "basic-ratelimit": "Request rate limit",
};

export function isRateLimitPolicy(name: string): boolean {
  return name in MODEL_RATE_LIMIT_POLICIES;
}

/** The catalog slice behind "Add rate limit". */
export function filterModelRateLimitPolicies(
  policies: GuardrailDefinition[],
): GuardrailDefinition[] {
  return policies.filter((p) => isRateLimitPolicy(p.name));
}

/** The catalog slice behind "Add guardrail": what provider and agent forms list as guardrails. */
export function filterModelGuardrailPolicies(
  policies: GuardrailDefinition[],
): GuardrailDefinition[] {
  return filterGuardrailPolicies(policies, globalConfig?.guardrailCapabilities).filter(
    (p) => !isRateLimitPolicy(p.name),
  );
}

/** Everything a Model policy row may hold (used when editing a row). */
export function filterModelPolicies(policies: GuardrailDefinition[]): GuardrailDefinition[] {
  const allowed = new Set([
    ...filterModelRateLimitPolicies(policies),
    ...filterModelGuardrailPolicies(policies),
  ]);
  return policies.filter((p) => allowed.has(p));
}

const UNIT_WORDS: Record<string, [string, string]> = {
  s: ["second", "seconds"],
  m: ["minute", "minutes"],
  h: ["hour", "hours"],
};

/** "1h" → "hour", "24h" → "day", "30m" → "30 minutes"; anything else as written. */
export function durationLabel(duration: string): string {
  const match = /^(\d+)(s|m|h)$/.exec(duration.trim());
  if (!match) return duration;
  const n = Number(match[1]);
  const unit = match[2];
  if (unit === "h" && n % 168 === 0) return n === 168 ? "week" : `${n / 168} weeks`;
  if (unit === "h" && n % 24 === 0) return n === 24 ? "day" : `${n / 24} days`;
  const [one, many] = UNIT_WORDS[unit];
  return n === 1 ? one : `${n} ${many}`;
}

type LimitEntry = { count?: unknown; requests?: unknown; duration?: unknown };

function limitLines(list: unknown, noun: string, field: "count" | "requests"): string[] {
  if (!Array.isArray(list)) return [];
  return (list as LimitEntry[]).flatMap((entry) => {
    const amount = Number(entry?.[field]);
    if (!Number.isFinite(amount) || typeof entry?.duration !== "string") return [];
    return [`${amount.toLocaleString("en-US")} ${noun} per ${durationLabel(entry.duration)}`];
  });
}

/** "100,000 total tokens per hour" for a rate-limit row; undefined for anything else. */
export function rateLimitSummary(policy: PolicySelection): string | undefined {
  const settings = policy.settings ?? {};
  let lines: string[] = [];
  if (policy.name === "token-based-ratelimit") {
    lines = [
      ...limitLines(settings.totalTokenLimits, "total tokens", "count"),
      ...limitLines(settings.promptTokenLimits, "prompt tokens", "count"),
      ...limitLines(settings.completionTokenLimits, "completion tokens", "count"),
    ];
  } else if (policy.name === "basic-ratelimit") {
    lines = limitLines(settings.limits, "requests", "requests");
  }
  return lines.length ? lines.join(" · ") : undefined;
}

/** "Token-based rate limit" from "token-based-ratelimit" when no display name is known. */
export function policyLabel(policy: { name: string; displayName?: string }): string {
  if (policy.displayName) return policy.displayName;
  if (MODEL_RATE_LIMIT_POLICIES[policy.name]) return MODEL_RATE_LIMIT_POLICIES[policy.name];
  const words = policy.name.replace(/[-_]+/g, " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}
