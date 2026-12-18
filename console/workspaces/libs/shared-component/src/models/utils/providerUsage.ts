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

// How Models use an LLM provider: which of their targets are on it, and the requests they make
// through its route, for the provider's pages.

import type {
  LLMAccessControl,
  LLMProviderExposure,
  ModelDocument,
  ModelTarget,
} from "@agent-management-platform/types";

/** The delete refusal for a provider that Models target (409, data.models). */
export const LLM_PROVIDER_USED_BY_MODELS = "LLM_PROVIDER_USED_BY_MODELS";
/** The refusal for making a provider Models only while LLM proxies use its route (409). */
export const PROVIDER_ROUTE_IN_USE = "PROVIDER_ROUTE_IN_USE";

export const isModelsOnly = (exposure: LLMProviderExposure | undefined): boolean =>
  exposure === "none";

/** A request a Model makes through a provider's route. */
export interface ProviderRequest {
  method: string;
  path: string;
}

/**
 * The request a Model's target makes on a provider, by the provider's template, with the
 * target's upstream model name filled in. Mirrors the paths the gateway's openai-to-*
 * transformers write upstream. Undefined for a template it doesn't know.
 */
export function providerRequestFor(
  template: string | undefined,
  upstreamModel: string,
): ProviderRequest | undefined {
  const model = upstreamModel || "{model}";
  switch (template) {
    case "openai":
      return { method: "POST", path: "/chat/completions" };
    case "azure-openai":
      return { method: "POST", path: `/openai/deployments/${model}/chat/completions` };
    case "anthropic":
      return { method: "POST", path: "/v1/messages" };
    case "gemini":
      return { method: "POST", path: `/v1beta/models/${model}:generateContent` };
    case "awsbedrock":
      return { method: "POST", path: `/model/${model}/converse` };
    case "mistralai":
      return { method: "POST", path: "/v1/chat/completions" };
    default:
      return undefined;
  }
}

const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** Whether an access-control path pattern (with {params} and a trailing *) matches a path. */
export function pathPatternMatches(pattern: string, path: string): boolean {
  const trimmed = pattern.trim();
  if (!trimmed || trimmed === "*" || trimmed === "/*") return true;
  const source = trimmed
    .split(/(\{[^}]*\}|\*)/)
    .map((part) => {
      if (part === "*") return ".*";
      if (part.startsWith("{") && part.endsWith("}")) return "[^/]+";
      return escapeRegExp(part);
    })
    .join("");
  return new RegExp(`^${source}/?$`).test(path);
}

/** Whether a provider's access control lets a request through. No access control allows all. */
export function accessControlAllows(
  accessControl: LLMAccessControl | undefined,
  request: ProviderRequest,
): boolean {
  if (!accessControl) return true;
  const matched = (accessControl.exceptions ?? []).some(
    (e) =>
      (e.methods.length === 0 ||
        e.methods.some((m) => m === "*" || m.toUpperCase() === request.method)) &&
      pathPatternMatches(e.path, request.path),
  );
  return accessControl.mode === "deny_all" ? matched : !matched;
}

/** The Model's targets on one provider (named by its handle). */
export function targetsOnProvider(model: ModelDocument, providerHandle: string): ModelTarget[] {
  return model.spec.targets.filter((t) => t.provider === providerHandle);
}

/** "alias · name" when the target has its own alias, else the name. */
export function targetLabel(target: ModelTarget): string {
  return target.alias && target.alias !== target.name
    ? `${target.alias} · ${target.name}`
    : target.name;
}

/** "A", "A and B", "A, B and C". */
export function joinNames(names: string[]): string {
  if (names.length <= 1) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}
