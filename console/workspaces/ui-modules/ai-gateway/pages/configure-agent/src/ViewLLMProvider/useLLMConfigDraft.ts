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

import { useCallback, useEffect, useMemo, useState } from "react";
import type { PolicySelection as GuardrailSelection } from "@agent-management-platform/shared-component";
import type {
  AgentModelConfigResponse,
  LLMRoutingConfig,
} from "@agent-management-platform/types";
import { routingProblem } from "../utils/routing";
import {
  isLLMConfigDirty,
  type LLMConfigDraft,
  type ResilienceDraft,
  type ResilienceErrors,
  validateResilienceByEnv,
  validateResilienceDuration,
} from "./llmConfigForm";

/**
 * The edits the page holds on a model config, per environment, until they are saved: the
 * guardrails, resilience timeouts, environment variable names, a newly picked provider, the
 * routing and the name. Seeds them from the config each time it loads; the handlers edit the
 * selected environment.
 */
export function useLLMConfigDraft(
  config: AgentModelConfigResponse | undefined,
  selectedEnvName: string,
) {
  const [guardrailsByEnv, setGuardrailsByEnv] = useState<
    Record<string, GuardrailSelection[]>
  >({});
  const [resilienceByEnv, setResilienceByEnv] = useState<
    Record<string, ResilienceDraft>
  >({});
  const [resilienceErrorsByEnv, setResilienceErrorsByEnv] = useState<
    Record<string, ResilienceErrors>
  >({});
  const [envVarNames, setEnvVarNames] = useState<Record<string, string>>({});
  // pending provider uuid per env — set when user picks in the drawer, applied on save
  const [pendingProviderByEnv, setPendingProviderByEnv] = useState<Record<string, string>>({});
  // Routing as edited per env, applied on save: absent while it is the saved one, null when
  // turned off.
  const [routingByEnv, setRoutingByEnv] = useState<Record<string, LLMRoutingConfig | null>>({});
  // The name as edited; null while it is the saved one. Read-only until unlocked.
  const [editedName, setEditedName] = useState<string | null>(null);

  const routingInvalid = Object.values(routingByEnv).some(
    (r) => r !== null && routingProblem(r) !== undefined,
  );

  useEffect(() => {
    if (!config) return;

    const nextNames: Record<string, string> = {};
    for (const ev of config.environmentVariables ?? []) {
      nextNames[ev.key] = ev.name;
    }
    setEnvVarNames(nextNames);

    const nextByEnv: Record<string, GuardrailSelection[]> = {};
    for (const [envName, m] of Object.entries(config.envMappings ?? {})) {
      const envPolicies = m.configuration?.policies ?? [];
      const seen = new Set<string>();
      const envGuardrails: GuardrailSelection[] = [];
      for (const p of envPolicies) {
        const key = `${p.name}@${p.version}`;
        if (seen.has(key)) continue;
        seen.add(key);
        const params = p.paths?.[0]?.params;
        envGuardrails.push({
          name: p.name,
          version: p.version,
          settings: (params ?? {}) as Record<string, unknown>,
        });
      }
      nextByEnv[envName] = envGuardrails;
    }
    setGuardrailsByEnv(nextByEnv);

    const nextResilienceByEnv: Record<string, { timeout: string; idleTimeout: string }> = {};
    for (const [envName, m] of Object.entries(config.envMappings ?? {})) {
      nextResilienceByEnv[envName] = {
        timeout: m.configuration?.resilience?.timeout ?? "",
        idleTimeout: m.configuration?.resilience?.idleTimeout ?? "",
      };
    }
    setResilienceByEnv(nextResilienceByEnv);
    setResilienceErrorsByEnv({});
  }, [config]);

  // The edits as the dirty check and the save read them.
  const values: LLMConfigDraft = useMemo(
    () => ({
      guardrailsByEnv,
      resilienceByEnv,
      envVarNames,
      pendingProviderByEnv,
      routingByEnv,
      editedName,
    }),
    [guardrailsByEnv, resilienceByEnv, envVarNames, pendingProviderByEnv, routingByEnv, editedName],
  );

  const isDirty = useMemo(() => isLLMConfigDirty(config, values), [config, values]);

  const handleAddGuardrail = useCallback(
    (guardrail: GuardrailSelection) => {
      setGuardrailsByEnv((prev) => {
        const envList = prev[selectedEnvName] ?? [];
        if (
          envList.some(
            (g) =>
              g.name === guardrail.name && g.version === guardrail.version,
          )
        )
          return prev;
        return { ...prev, [selectedEnvName]: [...envList, guardrail] };
      });
    },
    [selectedEnvName],
  );

  const handleEditGuardrail = useCallback(
    (guardrail: GuardrailSelection) => {
      setGuardrailsByEnv((prev) => {
        const envList = prev[selectedEnvName] ?? [];
        return {
          ...prev,
          [selectedEnvName]: envList.map((g) =>
            g.name === guardrail.name && g.version === guardrail.version
              ? guardrail
              : g,
          ),
        };
      });
    },
    [selectedEnvName],
  );

  const handleRemoveGuardrail = useCallback(
    (gName: string, gVersion: string) => {
      setGuardrailsByEnv((prev) => {
        const envList = prev[selectedEnvName] ?? [];
        return {
          ...prev,
          [selectedEnvName]: envList.filter(
            (g) => !(g.name === gName && g.version === gVersion),
          ),
        };
      });
    },
    [selectedEnvName],
  );

  const handleResilienceTimeoutChange = useCallback(
    (value: string) => {
      setResilienceByEnv((prev) => ({
        ...prev,
        [selectedEnvName]: { ...prev[selectedEnvName], timeout: value, idleTimeout: prev[selectedEnvName]?.idleTimeout ?? "" },
      }));
    },
    [selectedEnvName],
  );

  const handleResilienceIdleTimeoutChange = useCallback(
    (value: string) => {
      setResilienceByEnv((prev) => ({
        ...prev,
        [selectedEnvName]: { ...prev[selectedEnvName], idleTimeout: value, timeout: prev[selectedEnvName]?.timeout ?? "" },
      }));
    },
    [selectedEnvName],
  );

  const handleResilienceTimeoutBlur = useCallback(() => {
    const value = resilienceByEnv[selectedEnvName]?.timeout ?? "";
    setResilienceErrorsByEnv((prev) => ({
      ...prev,
      [selectedEnvName]: { ...prev[selectedEnvName], timeout: validateResilienceDuration(value) },
    }));
  }, [selectedEnvName, resilienceByEnv]);

  const handleResilienceIdleTimeoutBlur = useCallback(() => {
    const value = resilienceByEnv[selectedEnvName]?.idleTimeout ?? "";
    const idleTimeout = validateResilienceDuration(value);
    setResilienceErrorsByEnv((prev) => ({
      ...prev,
      [selectedEnvName]: { ...prev[selectedEnvName], idleTimeout },
    }));
  }, [selectedEnvName, resilienceByEnv]);

  const handleSelectProvider = useCallback(
    (uuid: string) => {
      if (!selectedEnvName) return;
      setPendingProviderByEnv((prev) => ({
        ...prev,
        [selectedEnvName]: uuid,
      }));
      // A different provider's gateways may not support the guardrails
      // already selected for this env — clear them so only guardrails
      // valid for the newly-picked provider can be re-added and saved.
      setGuardrailsByEnv((prev) => ({
        ...prev,
        [selectedEnvName]: [],
      }));
    },
    [selectedEnvName],
  );

  // Shows what is wrong with any environment's resilience fields; true when all are valid.
  const validateAllResilience = useCallback(() => {
    const { errors: nextResilienceErrors, hasError: hasResilienceError } =
      validateResilienceByEnv(resilienceByEnv);
    if (hasResilienceError) {
      setResilienceErrorsByEnv(nextResilienceErrors);
      return false;
    }
    return true;
  }, [resilienceByEnv]);

  // Drops the provider, routing and name edits (cancel).
  const discardDraft = useCallback(() => {
    setPendingProviderByEnv({});
    setRoutingByEnv({});
    setEditedName(null);
  }, []);

  // Clears what a save applied; a name typed while it was pending stays a draft.
  const markSaved = useCallback((submittedName: string | null) => {
    setPendingProviderByEnv({});
    setRoutingByEnv({});
    setEditedName((current) => (current === submittedName ? null : current));
  }, []);

  return {
    guardrailsByEnv,
    resilienceByEnv,
    resilienceErrorsByEnv,
    envVarNames,
    setEnvVarNames,
    pendingProviderByEnv,
    routingByEnv,
    setRoutingByEnv,
    editedName,
    setEditedName,
    values,
    routingInvalid,
    isDirty,
    validateAllResilience,
    discardDraft,
    markSaved,
    handleAddGuardrail,
    handleEditGuardrail,
    handleRemoveGuardrail,
    handleResilienceTimeoutChange,
    handleResilienceIdleTimeoutChange,
    handleResilienceTimeoutBlur,
    handleResilienceIdleTimeoutBlur,
    handleSelectProvider,
  };
}

export type LLMConfigDraftState = ReturnType<typeof useLLMConfigDraft>;
