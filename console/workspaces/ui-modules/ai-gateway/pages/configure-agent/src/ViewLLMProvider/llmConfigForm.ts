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
  AgentModelConfigResponse,
  Environment,
  LLMRoutingConfig,
  UpdateAgentModelConfigRequest,
} from "@agent-management-platform/types";
import type { PolicySelection as GuardrailSelection } from "@agent-management-platform/shared-component";
import { routingChanged, routingForRequest } from "../utils/routing";

export const DURATION_PATTERN = /^\d+(ms|s|m|h)$/;

export function validateResilienceDuration(value: string): string | null {
  if (value.trim() === "" || DURATION_PATTERN.test(value.trim())) return null;
  return "Enter a duration like 5s, 500ms, or 1m";
}

export function generateDisplayName(key: string): string {
  switch (key) {
    case "apikey":
      return "API Key for authenticating with the LLM provider";
    case "url":
      return "Base URL of the LLM provider";
    default:
      return key.replace(/([A-Z])/g, " $1").replace(/^./, (str) => str.toUpperCase()); // Add space before capital letters and capitalize the first letter

  }
}

/** The request and idle timeouts as typed for one environment. */
export type ResilienceDraft = { timeout: string; idleTimeout: string };

/** The validation message, if any, of each resilience field of one environment. */
export type ResilienceErrors = { timeout?: string | null; idleTimeout?: string | null };

/** What the page edits on a config, per environment where it differs, applied on save. */
export interface LLMConfigDraft {
  guardrailsByEnv: Record<string, GuardrailSelection[]>;
  resilienceByEnv: Record<string, ResilienceDraft>;
  envVarNames: Record<string, string>;
  pendingProviderByEnv: Record<string, string>;
  routingByEnv: Record<string, LLMRoutingConfig | null>;
  editedName: string | null;
}

/** Whether the draft differs from the saved config. */
export function isLLMConfigDirty(
  config: AgentModelConfigResponse | undefined,
  draft: LLMConfigDraft,
): boolean {
  const {
    envVarNames,
    guardrailsByEnv,
    resilienceByEnv,
    pendingProviderByEnv,
    routingByEnv,
    editedName,
  } = draft;
  if (!config) return false;

  // Check pending provider changes
  if (Object.keys(pendingProviderByEnv).length > 0) return true;
  for (const [envName, edited] of Object.entries(routingByEnv)) {
    if (routingChanged(config.envMappings?.[envName]?.configuration?.routing, edited)) {
      return true;
    }
  }

  if (editedName !== null && editedName.trim() !== config.name) return true;

  // Check env var names
  for (const ev of config.environmentVariables ?? []) {
    if ((envVarNames[ev.key] ?? ev.name) !== ev.name) return true;
  }

  // Check guardrails
  for (const [envName, m] of Object.entries(config.envMappings ?? {})) {
    const origPolicies = m.configuration?.policies ?? [];
    const edited = guardrailsByEnv[envName] ?? [];
    if (origPolicies.length !== edited.length) return true;
    for (let i = 0; i < origPolicies.length; i++) {
      const orig = origPolicies[i];
      const edit = edited[i];
      if (orig.name !== edit?.name || orig.version !== edit?.version) return true;
      const origParams = orig.paths?.[0]?.params ?? {};
      const editParams = edit?.settings ?? {};
      if (JSON.stringify(origParams) !== JSON.stringify(editParams)) return true;
    }
  }

  // Check resilience overrides
  for (const [envName, m] of Object.entries(config.envMappings ?? {})) {
    const origTimeout = m.configuration?.resilience?.timeout ?? "";
    const origIdleTimeout = m.configuration?.resilience?.idleTimeout ?? "";
    const edited = resilienceByEnv[envName];
    if ((edited?.timeout ?? "").trim() !== origTimeout) return true;
    if ((edited?.idleTimeout ?? "").trim() !== origIdleTimeout) return true;
  }

  return false;
}

/** Validates every environment's resilience fields; hasError when any is invalid. */
export function validateResilienceByEnv(
  resilienceByEnv: Record<string, ResilienceDraft>,
): { errors: Record<string, ResilienceErrors>; hasError: boolean } {
  const nextResilienceErrors: Record<string, ResilienceErrors> = {};
  let hasResilienceError = false;
  for (const [envName, r] of Object.entries(resilienceByEnv)) {
    const timeoutError = validateResilienceDuration(r.timeout);
    const idleTimeoutError = validateResilienceDuration(r.idleTimeout);
    if (timeoutError || idleTimeoutError) hasResilienceError = true;
    nextResilienceErrors[envName] = { timeout: timeoutError, idleTimeout: idleTimeoutError };
  }
  return { errors: nextResilienceErrors, hasError: hasResilienceError };
}

/**
 * The envMappings of an update request: each active environment with a saved or a newly
 * picked provider, with the draft's guardrails, resilience and routing applied.
 */
export function buildEnvMappingsUpdate(
  config: AgentModelConfigResponse,
  environments: Pick<Environment, "name">[],
  draft: Pick<
    LLMConfigDraft,
    "guardrailsByEnv" | "resilienceByEnv" | "pendingProviderByEnv" | "routingByEnv"
  >,
  providers: { uuid: string; id: string }[],
) {
  const { guardrailsByEnv, resilienceByEnv, pendingProviderByEnv, routingByEnv } = draft;
  const envMappings: Record<
    string,
    {
      providerName?: string;
      routing?: LLMRoutingConfig | null;
      configuration: {
        policies?: {
          name: string;
          version: string;
          paths: {
            path: string;
            methods: string[];
            params: Record<string, unknown>;
          }[];
        }[];
        resilience?: { timeout?: string; idleTimeout?: string };
      };
    }
  > = {};

  // Cover active environments that already have a mapping and ones that only
  // gained a provider in this session (newly selected for an empty env).
  // Deleted environments are returned by the backend under their UUID as a
  // fallback key; sending that UUID back as an environment name makes update
  // fail before reconciliation can remove the stale mapping.
  const activeEnvNames = new Set(environments.map((env) => env.name));
  const editedEnvNames = new Set([
    ...Object.keys(config.envMappings ?? {}).filter((envName) =>
      activeEnvNames.has(envName),
    ),
    ...Object.keys(pendingProviderByEnv).filter((envName) =>
      activeEnvNames.has(envName),
    ),
  ]);

  for (const envName of editedEnvNames) {
    const pConfig = config.envMappings?.[envName]?.configuration;
    // Resolve provider name: use pending selection if changed, else keep original
    const pendingUuid = pendingProviderByEnv[envName];
    const resolvedProviderName = pendingUuid
      ? (providers.find((p) => p.uuid === pendingUuid)?.id ?? pConfig?.providerName)
      : pConfig?.providerName;

    // Skip environments that have neither an existing nor a newly picked provider.
    if (!resolvedProviderName) continue;

    // Resolve resilience overrides: edited value if the env was touched this
    // session, else preserve the originally stored override. Blank fields are
    // omitted so the gateway's own default timeout applies.
    const editedResilience = resilienceByEnv[envName];
    const resolvedResilience = editedResilience !== undefined
      ? {
        timeout: editedResilience.timeout.trim() || undefined,
        idleTimeout: editedResilience.idleTimeout.trim() || undefined,
      }
      : {
        timeout: pConfig?.resilience?.timeout,
        idleTimeout: pConfig?.resilience?.idleTimeout,
      };
    const resilience = resolvedResilience.timeout || resolvedResilience.idleTimeout
      ? resolvedResilience
      : undefined;

    const envGuardrails = guardrailsByEnv[envName];
    if (envGuardrails !== undefined) {
      // Environment was edited — build policies from edited guardrails
      const envPolicies =
        envGuardrails.length > 0
          ? envGuardrails.map((g) => ({
            name: g.name,
            version: g.version,
            paths: [
              {
                path: "/*",
                methods: ["*"],
                params: g.settings ?? {},
              },
            ],
          }))
          : undefined;
      envMappings[envName] = {
        providerName: resolvedProviderName,
        configuration: { policies: envPolicies, resilience },
      };
    } else {
      // Environment not loaded — preserve original policies intact
      envMappings[envName] = {
        providerName: resolvedProviderName,
        configuration: {
          policies: pConfig?.policies?.map((p) => ({
            name: p.name,
            version: p.version,
            paths: p.paths.map((pp) => ({
              path: pp.path,
              methods: pp.methods,
              params: pp.params ?? {},
            })),
          })),
          resilience,
        },
      };
    }

    // Edited routing goes with the save (null turns it off); otherwise it stays as stored.
    if (envName in routingByEnv) {
      const edited = routingByEnv[envName];
      if (routingChanged(pConfig?.routing, edited)) {
        envMappings[envName].routing = edited ? routingForRequest(edited) : null;
      }
    }
  }
  return envMappings;
}

/** The body of the request that saves the draft. */
export function buildConfigUpdateBody(
  config: AgentModelConfigResponse,
  environments: Pick<Environment, "name">[],
  draft: LLMConfigDraft,
  providers: { uuid: string; id: string }[],
): UpdateAgentModelConfigRequest {
  const { envVarNames, editedName } = draft;
  return {
    name: editedName?.trim() || config.name,
    envMappings: buildEnvMappingsUpdate(config, environments, draft, providers),
    environmentVariables: Object.keys(envVarNames).length > 0
      ? Object.entries(envVarNames)
        .filter(([, n]) => n.trim() !== "")
        .map(([key, n]) => ({ key, name: n.trim() }))
      : undefined,
  };
}
