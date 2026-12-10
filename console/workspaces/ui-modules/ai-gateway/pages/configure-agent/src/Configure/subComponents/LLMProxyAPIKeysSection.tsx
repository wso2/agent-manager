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

import {
  useCreateLLMConfigAPIKey,
  useListLLMConfigAPIKeys,
  useRevokeLLMConfigAPIKey,
  useRotateLLMConfigAPIKey,
} from "@agent-management-platform/api-client";
import { SingleAPIKeyManager } from "@agent-management-platform/shared-component";
import { useFeatureAccess } from "@agent-management-platform/feature-management";

export type LLMProxyAPIKeysSectionProps = {
  orgName: string | undefined;
  projName: string | undefined;
  agentName: string | undefined;
  /** Model configuration UUID. */
  configId: string | undefined;
  /** Selected environment name. */
  envName: string | undefined;
  /** Overrides the explanation, e.g. for a configuration that binds a Model. */
  description?: string;
  emptyDescription?: string;
  /** Display name of a generated key. */
  keyDisplayName?: string;
};

/**
 * Manages the single API key for an external agent's model configuration in the
 * selected environment. The key is resolved server-side from the configuration +
 * environment to the backing LLM proxy, so the box never depends on a proxy
 * identifier being present in the config response.
 */
export function LLMProxyAPIKeysSection({
  orgName,
  projName,
  agentName,
  configId,
  envName,
  description = "Generate an API key to authenticate this agent's requests to the LLM provider through the gateway. Only one key can exist per configuration.",
  emptyDescription = "Generate an API key to authenticate requests to this LLM provider.",
  keyDisplayName = "LLM provider API key",
}: LLMProxyAPIKeysSectionProps) {
  const canManageKeys = useFeatureAccess("agent_api_key_manage");
  const { data, isLoading, isError } = useListLLMConfigAPIKeys({
    orgName,
    projName,
    agentName,
    configId,
    envName,
  });

  const { mutateAsync: createKey, isPending: isCreating } =
    useCreateLLMConfigAPIKey();
  const { mutateAsync: rotateKey, isPending: isRotating } =
    useRotateLLMConfigAPIKey();
  const { mutate: revokeKey, isPending: isRevoking } =
    useRevokeLLMConfigAPIKey();

  const apiKey = data?.keys?.[0];

  const hasParams = !!(orgName && projName && agentName && configId && envName);
  const keyName = () =>
    `llm-config-${configId}-${Math.random().toString(36).slice(2, 10)}`;

  const handleGenerate = async () => {
    if (!hasParams) return undefined;
    const res = await createKey({
      params: { orgName, projName, agentName, configId, envName },
      body: { name: keyName(), displayName: keyDisplayName },
    });
    return res.apiKey;
  };

  const handleRegenerate = async () => {
    if (!hasParams || !apiKey) return undefined;
    const res = await rotateKey({
      params: { orgName, projName, agentName, configId, envName, keyName: apiKey.name },
      body: {},
    });
    return res.apiKey;
  };

  const handleDelete = () => {
    if (!hasParams || !apiKey) return;
    revokeKey({ orgName, projName, agentName, configId, envName, keyName: apiKey.name });
  };

  return (
    <SingleAPIKeyManager
      scopeKey={`${configId ?? ""}:${envName ?? ""}`}
      description={description}
      apiKey={apiKey}
      isLoading={isLoading}
      isError={isError}
      isGenerating={isCreating}
      isRegenerating={isRotating}
      isDeleting={isRevoking}
      emptyDescription={emptyDescription}
      onGenerate={handleGenerate}
      onRegenerate={handleRegenerate}
      onDelete={handleDelete}
      readOnly={!canManageKeys}
    />
  );
}

export default LLMProxyAPIKeysSection;
